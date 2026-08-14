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
 * - ZRAM：/sys/block/zramN/mem_used_total（已压缩占用）与 disksize（容量），字节；
 *   普通读取被 SELinux 拒绝时经 [RootExec] 以 root 重读。
 *
 * 约定：
 * - [sample] 在 IO 线程执行；任一来源不可读时对应字段为 null，UI 显示「不可用」/ 隐藏对应行，不抛异常；
 * - 无 ZRAM 设备时 zram 字段为 null；SwapTotal 为 0（无交换分区）时 swap 字段为 null。
 */
object MemoryMonitor {

    private const val KIB = 1024L

    /** 读取一次内存采样（IO 线程）。 */
    suspend fun sample(): MemorySample = withContext(Dispatchers.IO) { readSample() }

    private fun readSample(): MemorySample {
        val meminfo = readMeminfo()
        val totalKb = meminfo["MemTotal"]
        val availableKb = meminfo["MemAvailable"] ?: meminfo["MemFree"]
        val swapTotalKb = meminfo["SwapTotal"] ?: 0L
        val swapFreeKb = meminfo["SwapFree"]
        val zram = readZram()
        return MemorySample(
            totalBytes = totalKb?.times(KIB),
            usedPercent = if (totalKb != null && totalKb > 0L && availableKb != null) {
                (100f - availableKb * 100f / totalKb).coerceIn(0f, 100f)
            } else {
                null
            },
            zramUsedBytes = zram?.first,
            zramCapacityBytes = zram?.second,
            swapUsedBytes = if (swapTotalKb > 0L && swapFreeKb != null) {
                (swapTotalKb - swapFreeKb).coerceAtLeast(0L) * KIB
            } else {
                null
            },
            swapTotalBytes = if (swapTotalKb > 0L) swapTotalKb * KIB else null,
        )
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

    /** ZRAM 占用与容量（字节）；无 ZRAM 设备或不可读返回 null。 */
    private fun readZram(): Pair<Long, Long>? {
        val dir = firstZramDir() ?: return null
        val used = readSysfs("$dir/mem_used_total")?.toLongOrNull() ?: return null
        val capacity = readSysfs("$dir/disksize")?.toLongOrNull() ?: return null
        if (capacity <= 0L) return null
        return used to capacity
    }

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
