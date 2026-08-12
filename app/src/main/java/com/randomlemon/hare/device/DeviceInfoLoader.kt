package com.randomlemon.hare.device

import android.app.ActivityManager
import android.content.Context
import android.os.Build
import java.io.File
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * 设备硬件信息加载器：纯数据层，不依赖任何 UI。
 *
 * 约定：
 * - 单一入口 [load] 在 IO 线程执行，返回全部字段；
 * - 每个字段独立容错，来源不可用时该字段为「未知」，不抛异常；
 * - 新增硬件信息字段：在 [DeviceInfo] 增加属性，在本加载器添加对应读取函数；
 *   UI 只依赖 [DeviceInfo]，无需感知读取实现细节。
 */
object DeviceInfoLoader {

    /** 加载全部设备硬件信息（IO 线程）。 */
    suspend fun load(context: Context): DeviceInfo = withContext(Dispatchers.IO) {
        DeviceInfo(
            phoneModel = readPhoneModel(),
            cpuModel = readCpuModel(),
            ramCapacity = readRamCapacity(context),
            ramFrequency = readRamFrequency(),
        )
    }

    private fun readPhoneModel(): String {
        val manufacturer = Build.MANUFACTURER?.takeIf { it.isNotBlank() }
        val model = Build.MODEL?.takeIf { it.isNotBlank() }
        return when {
            manufacturer != null && model != null -> "$manufacturer $model"
            model != null -> model
            else -> "未知"
        }
    }

    /** 优先 API 31+ 的 SoC 字段（如 "Qualcomm SM8550"），否则解析 /proc/cpuinfo。 */
    private fun readCpuModel(): String {
        val socManufacturer = Build.SOC_MANUFACTURER?.takeIf { it.isNotBlank() }
        val socModel = Build.SOC_MODEL?.takeIf { it.isNotBlank() }
        val soc = if (socManufacturer != null && socModel != null) "$socManufacturer $socModel" else socModel ?: socManufacturer
        if (!soc.isNullOrBlank()) return soc
        val lines = runCatching { File("/proc/cpuinfo").readLines() }.getOrNull()
        if (lines != null) {
            for (key in listOf("Hardware", "model name", "Processor")) {
                val value = lines.firstOrNull { it.startsWith(key) }?.substringAfter(':')?.trim()
                if (!value.isNullOrBlank()) return value
            }
        }
        return "未知"
    }

    private fun readRamCapacity(context: Context): String {
        val activityManager = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
            ?: return "未知"
        val memoryInfo = ActivityManager.MemoryInfo()
        activityManager.getMemoryInfo(memoryInfo)
        return String.format(Locale.US, "%.1f GB", memoryInfo.totalMem / 1_073_741_824.0)
    }

    /**
     * 内存频率无公开 API：扫描 /sys/class/devfreq 下名称含 dram/ddr/mem 的节点（内核 devfreq 标准
     * 接口，DRAM 频率通用暴露点），取 cur_freq（为 0/缺失时退回 max_freq）的最大值；找不到则 "未知"。
     */
    private fun readRamFrequency(): String {
        val nodes = runCatching {
            File("/sys/class/devfreq").listFiles()?.filter { it.isDirectory }
        }.getOrNull() ?: return "未知"
        val keywords = listOf("dram", "ddr", "mem")
        var bestHz: Long? = null
        for (node in nodes) {
            val name = node.name.lowercase()
            if (!keywords.any { name.contains(it) }) continue
            val cur = runCatching { File(node, "cur_freq").readText().trim().toLongOrNull() }.getOrNull()
            val max = runCatching { File(node, "max_freq").readText().trim().toLongOrNull() }.getOrNull()
            val hz = cur?.takeIf { it > 0 } ?: max
            if (hz != null && (bestHz == null || hz > bestHz)) bestHz = hz
        }
        val hz = bestHz ?: return "未知"
        return if (hz >= 1_000_000_000L) {
            String.format(Locale.US, "%.2f GHz", hz / 1_000_000_000.0)
        } else {
            String.format(Locale.US, "%d MHz", hz / 1_000_000L)
        }
    }
}
