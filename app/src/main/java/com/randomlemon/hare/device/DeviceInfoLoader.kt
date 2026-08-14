package com.randomlemon.hare.device

import android.app.ActivityManager
import android.content.Context
import android.opengl.EGL14
import android.opengl.EGLConfig
import android.opengl.GLES20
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
            gpuModel = readGpuModel(),
        )
    }

    /** 仅加载 CPU 型号（IO 线程）；CPU 卡片复用，避免读取无关字段。 */
    suspend fun loadCpuModel(): String = withContext(Dispatchers.IO) { readCpuModel() }

    /** 仅加载显卡型号（IO 线程）；GPU 卡片复用，避免读取无关字段。 */
    suspend fun loadGpuModel(): String = withContext(Dispatchers.IO) { readGpuModel() }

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
        // Build.SOC_MANUFACTURER / SOC_MODEL 自 API 31 引入：低版本设备上直接访问该静态字段
        // 会抛 NoSuchFieldError，必须先判断版本；runCatching 兜底个别 ROM 的异常取值。
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            val soc = runCatching {
                val socManufacturer = Build.SOC_MANUFACTURER?.takeIf { it.isNotBlank() }
                val socModel = Build.SOC_MODEL?.takeIf { it.isNotBlank() }
                when {
                    socManufacturer != null && socModel != null -> "$socManufacturer $socModel"
                    socModel != null -> socModel
                    else -> socManufacturer
                }
            }.getOrNull()
            if (!soc.isNullOrBlank()) return soc
        }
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

    /** 显卡型号：通过无窗口的 EGL Pbuffer 上下文查询 GL_RENDERER（GPU 型号的标准来源）。 */
    private fun readGpuModel(): String =
        runCatching { queryGlRenderer() }.getOrNull()?.takeIf { it.isNotBlank() } ?: "未知"

    private fun queryGlRenderer(): String? {
        val display = EGL14.eglGetDisplay(EGL14.EGL_DEFAULT_DISPLAY)
        if (display == EGL14.EGL_NO_DISPLAY) return null
        val version = IntArray(2)
        if (!EGL14.eglInitialize(display, version, 0, version, 1)) return null
        try {
            val configs = arrayOfNulls<EGLConfig>(1)
            val numConfigs = IntArray(1)
            val attribs = intArrayOf(
                EGL14.EGL_RENDERABLE_TYPE, EGL14.EGL_OPENGL_ES2_BIT,
                EGL14.EGL_SURFACE_TYPE, EGL14.EGL_PBUFFER_BIT,
                EGL14.EGL_NONE,
            )
            if (!EGL14.eglChooseConfig(display, attribs, 0, configs, 0, 1, numConfigs, 0) || numConfigs[0] < 1) {
                return null
            }
            val config = configs[0] ?: return null
            val ctxAttribs = intArrayOf(EGL14.EGL_CONTEXT_CLIENT_VERSION, 2, EGL14.EGL_NONE)
            val context = EGL14.eglCreateContext(display, config, EGL14.EGL_NO_CONTEXT, ctxAttribs, 0)
                ?: return null
            try {
                val surfaceAttribs = intArrayOf(EGL14.EGL_WIDTH, 1, EGL14.EGL_HEIGHT, 1, EGL14.EGL_NONE)
                val surface = EGL14.eglCreatePbufferSurface(display, config, surfaceAttribs, 0)
                    ?: return null
                try {
                    if (!EGL14.eglMakeCurrent(display, surface, surface, context)) return null
                    return GLES20.glGetString(GLES20.GL_RENDERER)?.trim()
                } finally {
                    EGL14.eglMakeCurrent(display, EGL14.EGL_NO_SURFACE, EGL14.EGL_NO_SURFACE, EGL14.EGL_NO_CONTEXT)
                    EGL14.eglDestroySurface(display, surface)
                }
            } finally {
                EGL14.eglDestroyContext(display, context)
            }
        } finally {
            EGL14.eglTerminate(display)
        }
    }
}
