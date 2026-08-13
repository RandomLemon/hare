package com.randomlemon.hare.device

import android.os.SystemClock
import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * CPU 采样器（纯数据层，不依赖 UI）。
 *
 * 数据来源（按优先级）：
 * 1. root 直读：设备授予 root（Magisk/KernelSU/SuperSU 等提供 su）时，直接读取普通应用被
 *    SELinux 拒绝的 /proc/stat（系统与每核 jiffies，精确）与 /proc/loadavg（1/5/15 分钟负载）；
 * 2. cpuidle 回退：无 root 时沿用空闲驻留时间差值估算整机与每核占用
 *    （/sys/devices/system/cpu/cpuN/cpuidle/ 下各 state 的 time 文件，ns；真机内核标准暴露点）。
 *    内核未暴露 cpuidle 时（如模拟器 ranchu 内核）返回 null，UI 显示「不可用」；
 * 3. 每核当前频率始终读 sysfs（/sys/devices/system/cpu/cpuN/cpufreq/scaling_cur_freq，普通应用可读）。
 *
 * 约定：
 * - [sample] 在 IO 线程执行；占用基于相邻两次采样差值，来源可读但首次调用无历史差值时以 0% 占位，
 *   来源不可用（如模拟器无 cpuidle）时返回 null，UI 同样显示 0% 占位；
 * - 启动可用 [isRootAvailable] 探测 su 权限是否可用（与采样共用缓存与探测逻辑）；
 * - root 不可用或任一来源读取失败时对应字段回退（占用 null / 负载 null / 频率 0），不抛异常；
 * - 采样间隔由调用方决定（UI 侧控制刷新节奏）。
 */
object CpuMonitor {

    /** root 探测缓存时长：负结果也缓存，避免无 root 设备每秒重复拉起 su。 */
    private const val ROOT_PROBE_INTERVAL_MS = 10_000L

    /** root（su）可用性缓存；su 授予状态运行期可能变化，故周期性重探。 */
    @Volatile private var lastRootProbeMs: Long = 0L
    @Volatile private var lastRootAvailable: Boolean = false

    /** 各核心 cpuidle 空闲驻留时间（ns），顺序对应 CPU0..N（无 root 回退路径用）。 */
    @Volatile private var lastIdleNs: List<Long>? = null

    /** 上次 /proc/stat 的 jiffies 快照（root 路径用）。 */
    @Volatile private var lastJiffies: ProcStat? = null

    @Volatile private var lastSampleAtMs: Long = 0L

    private val whitespace = Regex("\\s+")

    /** 读取一次 CPU 采样（IO 线程）。 */
    suspend fun sample(): CpuSample = withContext(Dispatchers.IO) { readSample() }

    /** 启动探测：su 权限是否可用（IO 线程执行；结果缓存 [ROOT_PROBE_INTERVAL_MS]，与采样共用）。 */
    suspend fun isRootAvailable(): Boolean = withContext(Dispatchers.IO) { rootAvailable() }

    @Synchronized
    private fun readSample(): CpuSample {
        val now = SystemClock.uptimeMillis()
        val elapsedSec = (now - lastSampleAtMs) / 1000f
        lastSampleAtMs = now

        var systemCpuPercent: Float? = null
        var coreUsagePercent: List<Float>? = null
        if (rootAvailable()) {
            val jiffies = readProcStatJiffies()
            val prev = lastJiffies
            lastJiffies = jiffies
            if (jiffies != null) {
                val cores = parseOnlineCores()
                if (cores != null) {
                    if (prev != null) {
                        systemCpuPercent = usagePercent(jiffies.aggregate, prev.aggregate)
                        coreUsagePercent = cores.map { core ->
                            usagePercent(jiffies.byCore[core], prev.byCore[core]) ?: 0f
                        }
                    } else {
                        // 首次采样（或上次读取失败后恢复）：来源可读但无历史差值，0% 占位。
                        systemCpuPercent = 0f
                        coreUsagePercent = cores.map { 0f }
                    }
                }
            }
        }
        if (systemCpuPercent == null) {
            // cpuidle 回退：无 root 或 /proc/stat 不可读。
            // 注：root 直读期间不更新 lastIdleNs，root 失效后的首个回退样本历史陈旧，仅影响一次采样。
            val idleNs = runCatching { readAllIdleNs() }.getOrNull()
            val prevIdle = lastIdleNs
            lastIdleNs = idleNs
            val usable = idleNs != null && prevIdle != null && idleNs.size == prevIdle.size &&
                idleNs.isNotEmpty() && elapsedSec > 0f
            if (usable) {
                // 空闲占比 = 空闲差值 / 经过时间 / 核心数；占用 = 100 - 空闲占比
                systemCpuPercent =
                    (100f - idleNs.sum() / 1e9f / elapsedSec / idleNs.size * 100f).coerceIn(0f, 100f)
                coreUsagePercent = idleNs.mapIndexed { i, idle ->
                    (100f - (idle - prevIdle[i]) / 1e9f / elapsedSec * 100f).coerceIn(0f, 100f)
                }
            } else if (idleNs != null && prevIdle == null && idleNs.isNotEmpty()) {
                // 首次采样：cpuidle 可读但无历史差值，0% 占位。
                systemCpuPercent = 0f
                coreUsagePercent = idleNs.map { 0f }
            }
        }
        val load = readLoadAverages()
        return CpuSample(
            systemCpuPercent = systemCpuPercent,
            coreUsagePercent = coreUsagePercent,
            coreFrequenciesKHz = readCoreFrequencies(),
            loadAverage1m = load?.first,
            loadAverage5m = load?.second,
            loadAverage15m = load?.third,
        )
    }

    /** su 是否可用（每 [ROOT_PROBE_INTERVAL_MS] 重探一次；stderr 横幅不影响判定）。 */
    private fun rootAvailable(): Boolean {
        val now = SystemClock.uptimeMillis()
        if (now - lastRootProbeMs < ROOT_PROBE_INTERVAL_MS) return lastRootAvailable
        lastRootProbeMs = now
        lastRootAvailable = execRoot("id -u")?.lineSequence()?.any { it.trim() == "0" } == true
        return lastRootAvailable
    }

    /** 以 root 执行单条命令并返回 stdout；su 缺失/拒绝/失败返回 null。 */
    private fun execRoot(command: String): String? {
        val process = try {
            ProcessBuilder("su", "-c", command).redirectErrorStream(true).start()
        } catch (e: IOException) {
            return null
        }
        return try {
            val output = process.inputStream.bufferedReader().use { it.readText() }
            if (!process.waitFor(3, TimeUnit.SECONDS)) process.destroyForcibly()
            output
        } catch (e: IOException) {
            null
        }
    }

    /** 读取并解析 /proc/stat 为聚合行 + 各在线核心 jiffies；失败返回 null。 */
    private fun readProcStatJiffies(): ProcStat? {
        val text = execRoot("cat /proc/stat") ?: return null
        var aggregate: CpuJiffies? = null
        val byCore = mutableMapOf<Int, CpuJiffies>()
        for (line in text.lineSequence()) {
            if (!line.startsWith("cpu")) continue
            val tokens = line.trim().split(whitespace).filter { it.isNotEmpty() }
            if (tokens.size < 5) continue // "cpu" + user/nice/system/idle
            val jiffies = parseCpuLine(tokens) ?: continue
            if (tokens[0] == "cpu") {
                aggregate = jiffies
            } else {
                tokens[0].removePrefix("cpu").toIntOrNull()?.let { byCore[it] = jiffies }
            }
        }
        val agg = aggregate ?: return null
        if (byCore.isEmpty()) return null
        return ProcStat(aggregate = agg, byCore = byCore)
    }

    /** 解析 "user nice system idle iowait irq softirq steal" 为 (idle, total)；guest/guest_nice 已计入 user/nice。 */
    private fun parseCpuLine(tokens: List<String>): CpuJiffies? {
        val fields = tokens.drop(1).mapNotNull { it.toLongOrNull() }
        if (fields.size < 4) return null
        return CpuJiffies(
            idle = fields[3] + (fields.getOrNull(4) ?: 0L),
            total = fields.take(8).sum(),
        )
    }

    /** 两次采样间占用百分比；计数器回绕/热插拔导致的倒退视为无效返回 null。 */
    private fun usagePercent(current: CpuJiffies?, previous: CpuJiffies?): Float? {
        if (current == null || previous == null) return null
        val deltaTotal = current.total - previous.total
        val deltaIdle = current.idle - previous.idle
        if (deltaTotal <= 0L || deltaIdle < 0L || deltaIdle > deltaTotal) return null
        return (100f - deltaIdle * 100f / deltaTotal).coerceIn(0f, 100f)
    }

    /** 系统负载（1/5/15 分钟），仅 root 可读 /proc/loadavg；失败返回 null。 */
    private fun readLoadAverages(): Triple<Float, Float, Float>? {
        if (!rootAvailable()) return null
        val text = execRoot("cat /proc/loadavg") ?: return null
        val line = text.lineSequence().firstOrNull { l ->
            val f = l.trim().split(whitespace).filter { it.isNotEmpty() }
            f.size >= 4 && f.take(3).all { it.toFloatOrNull() != null } && f[3].contains('/')
        } ?: return null
        val fields = line.trim().split(whitespace).filter { it.isNotEmpty() }
        return Triple(fields[0].toFloat(), fields[1].toFloat(), fields[2].toFloat())
    }

    /** 各核心 cpuidle 全部 state 的 time 之和（ns）；cpuidle 不可用时返回 null。 */
    private fun readAllIdleNs(): List<Long>? {
        val cores = parseOnlineCores() ?: return null
        if (cores.isEmpty()) return null
        return buildList {
            for (core in cores) {
                val dir = File("/sys/devices/system/cpu/cpu$core/cpuidle")
                val states = dir.listFiles()?.filter { it.isDirectory && it.name.startsWith("state") }
                    ?: return null
                if (states.isEmpty()) return null
                var total = 0L
                for (s in states) {
                    val t = runCatching { File(s, "time").readText().trim().toLongOrNull() }.getOrNull() ?: continue
                    total += t
                }
                add(total)
            }
        }
    }

    /** 各核心当前频率（kHz），顺序对应 CPU0..N；解析 /sys/devices/system/cpu/online 的 "0-3,5-7" 列表。 */
    private fun readCoreFrequencies(): List<Long> {
        val cores = parseOnlineCores() ?: return emptyList()
        return buildList {
            for (core in cores) {
                val freq = runCatching {
                    File("/sys/devices/system/cpu/cpu$core/cpufreq/scaling_cur_freq")
                        .readText().trim().toLongOrNull()
                }.getOrNull()
                add(freq ?: 0L)
            }
        }
    }

    /** 解析 /sys/devices/system/cpu/online（如 "0-3"、"0-3,5-7"）为升序核心列表；失败返回 null。 */
    private fun parseOnlineCores(): List<Int>? {
        val online = runCatching { File("/sys/devices/system/cpu/online").readText().trim() }.getOrNull()
            ?: return null
        return buildList {
            for (part in online.split(',')) {
                val range = part.split('-')
                val start = range[0].toIntOrNull() ?: return null
                val end = range.getOrNull(1)?.toIntOrNull() ?: start
                if (end < start) return null
                addAll(start..end)
            }
        }
    }

    /** /proc/stat 一行 CPU 时间的 jiffies 汇总（idle 含 iowait）。 */
    private data class CpuJiffies(val idle: Long, val total: Long)

    /** /proc/stat 快照：聚合行（"cpu"）与各在线核心（"cpuN"）。 */
    private data class ProcStat(val aggregate: CpuJiffies, val byCore: Map<Int, CpuJiffies>)
}
