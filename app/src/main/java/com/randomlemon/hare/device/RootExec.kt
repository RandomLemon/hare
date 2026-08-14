package com.randomlemon.hare.device

import android.os.SystemClock
import java.io.IOException
import java.util.concurrent.TimeUnit

/**
 * su（root）执行器：探测 su 权限并执行单条命令（纯数据层，不依赖 UI）。
 *
 * 约定：
 * - 可用性缓存 [ROOT_PROBE_INTERVAL_MS]：负结果也缓存，避免无 root 设备每秒重复拉起 su；
 * - su 授予状态运行期可能变化，故周期性重探；
 * - CPU/GPU 采样器共用此探测缓存。
 */
object RootExec {

    /** root 探测缓存时长。 */
    private const val ROOT_PROBE_INTERVAL_MS = 10_000L

    @Volatile private var lastProbeMs: Long = 0L
    @Volatile private var lastAvailable: Boolean = false

    /** su 是否可用（每 [ROOT_PROBE_INTERVAL_MS] 重探一次；stderr 横幅不影响判定）。 */
    fun isAvailable(): Boolean {
        val now = SystemClock.uptimeMillis()
        if (now - lastProbeMs < ROOT_PROBE_INTERVAL_MS) return lastAvailable
        lastProbeMs = now
        lastAvailable = exec("id -u")?.lineSequence()?.any { it.trim() == "0" } == true
        return lastAvailable
    }

    /** 以 root 执行单条命令并返回 stdout；su 缺失/拒绝/失败返回 null。 */
    fun exec(command: String): String? {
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
}
