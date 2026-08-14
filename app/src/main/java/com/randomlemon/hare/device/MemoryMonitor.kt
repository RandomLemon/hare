package com.randomlemon.hare.device

import java.io.File
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * 内存采样器（纯数据层，不依赖 UI）。
 *
 * 数据来源：
 * - 总量/可用/swap：/proc/meminfo（MemTotal / MemAvailable（回退 MemFree）/ SwapTotal / SwapFree，
 *   单位 kB，普通应用可读）；
 * - swap 设备判定：/proc/swaps（设备路径是否含 zram；不可读时按「存在 zram 且 SwapTotal>0」推断）；
 * - ZRAM：swap 由 zram 提供时按交换视图展示（/proc/meminfo 的 Swap 统计，与 /proc/swaps 一致）；
 *   非 swap 场景读 /sys/block/zramN/mem_used_total（缺失时 mm_stat 第 3 列）与 disksize，字节；
 *   普通读取被 SELinux 拒绝时经 [RootExec] 以 root 重读。
 *
 * 约定：
 * - [sample] 在 IO 线程执行；任一来源不可读时对应字段为 null，UI 显示「不可用」/ 隐藏对应行，不抛异常；
 * - 无 ZRAM 设备时 zram 字段为 null；
 * - swap 由 zram 提供时（Android 常见配置）swap 字段为 null，仅 ZRAM 行展示，避免重复；
 * - SwapTotal 为 0（无交换分区）时 swap 字段为 null。
 */
object MemoryMonitor {

    private const val KIB = 1024L

    private val whitespace = Regex("\\s+")

    /** 读取一次内存采样（IO 线程）。 */
    suspend fun sample(): MemorySample = withContext(Dispatchers.IO) { readSample() }

    private fun readSample(): MemorySample {
        val meminfo = readMeminfo()
        val totalKb = meminfo["MemTotal"]
        val availableKb = meminfo["MemAvailable"] ?: meminfo["MemFree"]
        val swapTotalKb = meminfo["SwapTotal"] ?: 0L
        val swapFreeKb = meminfo["SwapFree"]
        // Android 常见配置为 zram 直接用作 swap：只显示 ZRAM 行（Swap 行隐藏避免重复）；
        // 此时 ZRAM 占用按交换视图展示（/proc/swaps 的已用/总量，与系统统计一致），
        // 而非 mm_stat 的压缩后占用。
        val zramBackedSwap = swapBackedByZram(swapTotalKb)
        val zram = if (zramBackedSwap) {
            zramFromSwap(swapTotalKb, swapFreeKb) ?: readZram()
        } else {
            readZram()
        }
        return MemorySample(
            totalBytes = totalKb?.times(KIB),
            usedBytes = if (totalKb != null && availableKb != null) {
                (totalKb - availableKb).coerceAtLeast(0L) * KIB
            } else {
                null
            },
            zramUsedBytes = zram?.first,
            zramCapacityBytes = zram?.second,
            swapUsedBytes = if (!zramBackedSwap && swapTotalKb > 0L && swapFreeKb != null) {
                (swapTotalKb - swapFreeKb).coerceAtLeast(0L) * KIB
            } else {
                null
            },
            swapTotalBytes = if (!zramBackedSwap && swapTotalKb > 0L) swapTotalKb * KIB else null,
        )
    }

    /**
     * ZRAM 行的交换视图：swap 已判定为 zram 提供时，用 /proc/meminfo 的 Swap 统计
     * （该 zram 设备已换入的数据量与总量，与 /proc/swaps 一致）作为 ZRAM 行数据；
     * SwapFree 缺失时返回 null（回退 sysfs 压缩视图）。
     */
    private fun zramFromSwap(swapTotalKb: Long, swapFreeKb: Long?): Pair<Long, Long>? {
        if (swapTotalKb <= 0L || swapFreeKb == null) return null
        val used = (swapTotalKb - swapFreeKb).coerceAtLeast(0L) * KIB
        return used to swapTotalKb * KIB
    }

    /**
     * swap 是否由 zram 提供：
     * - 优先解析 /proc/swaps 设备路径；全部 swap 设备均为 zram 时判定为 zram swap，
     *   内存卡只显示 ZRAM 行（存在非 zram 的真实 swap 时仍显示 Swap 行）；
     * - /proc/swaps 不可读时按 Android 常见配置推断：存在 zram 设备且 SwapTotal > 0。
     */
    private fun swapBackedByZram(swapTotalKb: Long): Boolean {
        val devices = readSwapDevices()
        if (devices.isNotEmpty()) return devices.all { it.contains("zram", ignoreCase = true) }
        return firstZramDir() != null && swapTotalKb > 0L
    }

    /** /proc/swaps 的 swap 设备路径（表头之后每行首列，如 /dev/block/zram0）；不可读返回空列表。 */
    private fun readSwapDevices(): List<String> {
        val text = readFileWithRoot("/proc/swaps") ?: return emptyList()
        return text.lineSequence()
            .drop(1)
            .mapNotNull { line ->
                line.trim().split(whitespace).firstOrNull()?.takeIf { it.startsWith('/') }
            }
            .toList()
    }

    /** 解析 /proc/meminfo 的 "Key: value kB" 行为 key → kB。 */
    private fun readMeminfo(): Map<String, Long> {
        val text = runCatching { File("/proc/meminfo").readText() }.getOrNull() ?: return emptyMap()
        return buildMap {
            for (line in text.lineSequence()) {
                val idx = line.indexOf(':')
                if (idx <= 0) continue
                val key = line.substring(0, idx).trim()
                val value = line.substring(idx + 1).trim().substringBefore(' ').toLongOrNull() ?: continue
                put(key, value)
            }
        }
    }

    /** ZRAM 占用与容量（字节）：优先 mem_used_total，缺失时读 mm_stat 第 3 列；无 ZRAM 设备返回 null。 */
    private fun readZram(): Pair<Long, Long>? {
        val dir = firstZramDir() ?: return null
        val used = readFileWithRoot("$dir/mem_used_total")?.toLongOrNull()
            ?: readMmStatUsed(dir)
            ?: return null
        val capacity = readFileWithRoot("$dir/disksize")?.toLongOrNull() ?: return null
        if (capacity <= 0L) return null
        return used to capacity
    }

    /** 新内核 mm_stat（"orig_data_size compr_data_size mem_used_total ..."）第 3 列。 */
    private fun readMmStatUsed(dir: String): Long? =
        readFileWithRoot("$dir/mm_stat")?.trim()?.split(whitespace)?.getOrNull(2)?.toLongOrNull()

    /** 首个 /sys/block/zramN；目录不可读（SELinux）时以 root 列出。 */
    private fun firstZramDir(): String? {
        val dirs = runCatching {
            File("/sys/block").listFiles()?.filter { it.isDirectory && it.name.startsWith("zram") }
        }.getOrNull()
        if (!dirs.isNullOrEmpty()) return dirs.first().absolutePath
        if (!RootExec.isAvailable()) return null
        return RootExec.exec("ls /sys/block")?.lineSequence()
            ?.map { it.trim() }?.firstOrNull { it.startsWith("zram") }
            ?.let { "/sys/block/$it" }
    }
}
