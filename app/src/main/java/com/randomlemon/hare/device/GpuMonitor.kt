package com.randomlemon.hare.device

import java.io.File
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * GPU 采样器（纯数据层，不依赖 UI）。
 *
 * 数据来源（Adreno KGSL 优先，Mali/devfreq 回退）：
 * - 频率（Hz）：/sys/class/kgsl/kgsl-3d0/gpuclk；回退 /sys/class/devfreq 下名称含 gpu/mali 的 cur_freq；
 * - 占用（0..100）：/sys/class/kgsl/kgsl-3d0/gpu_busy_percentage（"23 %"）；回退 /sys/kernel/gpu/gpu_busy。
 *
 * 约定：
 * - [sample] 在 IO 线程执行；sysfs 普通读取被 SELinux 拒绝时经 [RootExec] 以 root 重读；
 * - 任一来源不可读时对应字段为 null，UI 显示「不可用」/ 0% 占位，不抛异常；
 * - 采样间隔由调用方决定（UI 侧控制刷新节奏）。
 */
object GpuMonitor {

    private const val KGSL_GPUCLK = "/sys/class/kgsl/kgsl-3d0/gpuclk"
    private const val KGSL_BUSY = "/sys/class/kgsl/kgsl-3d0/gpu_busy_percentage"
    private const val MALI_BUSY = "/sys/kernel/gpu/gpu_busy"

    /** 读取一次 GPU 采样（IO 线程）。 */
    suspend fun sample(): GpuSample = withContext(Dispatchers.IO) { readSample() }

    private fun readSample(): GpuSample = GpuSample(
        gpuFrequencyHz = readFrequencyHz(),
        gpuUsagePercent = readUsagePercent(),
    )

    /** 优先 KGSL gpuclk（Hz），回退 devfreq 下 GPU 设备的 cur_freq（Hz）。 */
    private fun readFrequencyHz(): Long? =
        readSysfs(KGSL_GPUCLK)?.toLongOrNull() ?: readDevfreqFrequencyHz()

    /** 优先 KGSL gpu_busy_percentage，回退 Mali gpu_busy；两者均为百分比。 */
    private fun readUsagePercent(): Float? =
        parsePercent(readSysfs(KGSL_BUSY)) ?: parsePercent(readSysfs(MALI_BUSY))

    /** "23 %" / "23" → 23f；空值或解析失败返回 null。 */
    private fun parsePercent(raw: String?): Float? {
        if (raw == null) return null
        val text = raw.trim().removeSuffix("%").trim()
        return text.toFloatOrNull()?.coerceIn(0f, 100f)
    }

    /** /sys/class/devfreq 下名称含 gpu/mali 的 cur_freq（Hz）。目录普通读取被拒时以 root 列出并逐个读取。 */
    private fun readDevfreqFrequencyHz(): Long? {
        val candidates = runCatching {
            File("/sys/class/devfreq").listFiles()?.filter { it.isDirectory && isGpuDevfreq(it.name) }
        }.getOrNull()
        if (!candidates.isNullOrEmpty()) {
            for (dir in candidates) {
                readSysfs("${dir.absolutePath}/cur_freq")?.toLongOrNull()?.let { return it }
            }
            return null
        }
        if (!RootExec.isAvailable()) return null
        val names = RootExec.exec("ls /sys/class/devfreq")?.lineSequence()
            ?.map { it.trim() }?.filter { it.isNotEmpty() && isGpuDevfreq(it) } ?: return null
        for (name in names) {
            RootExec.exec("cat /sys/class/devfreq/$name/cur_freq")?.trim()?.toLongOrNull()?.let {
                return it
            }
        }
        return null
    }

    private fun isGpuDevfreq(name: String): Boolean =
        name.contains("gpu", ignoreCase = true) || name.contains("mali", ignoreCase = true)

    /** 普通读取，SELinux 拒绝时以 root 重读；两者均失败返回 null。 */
    private fun readSysfs(path: String): String? {
        val direct = runCatching { File(path).readText().trim() }.getOrNull()
            ?.takeIf { it.isNotEmpty() }
        if (direct != null) return direct
        if (!RootExec.isAvailable()) return null
        return RootExec.exec("cat $path")?.trim()?.takeIf { it.isNotEmpty() }
    }
}
