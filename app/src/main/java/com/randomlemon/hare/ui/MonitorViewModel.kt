package com.randomlemon.hare.ui

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.randomlemon.hare.device.CpuMonitor
import com.randomlemon.hare.device.CpuSample
import com.randomlemon.hare.device.GpuMonitor
import com.randomlemon.hare.device.GpuSample
import com.randomlemon.hare.device.MemoryMonitor
import com.randomlemon.hare.device.MemorySample
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/** 采样间隔与历史窗口长度（约 20 秒），CPU/GPU/内存共用。 */
internal const val SAMPLE_INTERVAL_MS = 1_000L
internal const val MAX_SAMPLES = 20

/**
 * 首页 CPU/GPU/内存采样历史的宿主。
 *
 * 采样循环运行在 [viewModelScope]：ViewModel 在 Activity 重建（旋转等）时存活，
 * 数据跨重建保留；切换底部页签只影响组合，不中断采样，返回首页时数据连续。
 */
class MonitorViewModel : ViewModel() {

    private val _cpuSamples = MutableStateFlow(emptyCpuHistory())
    val cpuSamples: StateFlow<List<CpuSample>> = _cpuSamples.asStateFlow()

    private val _gpuSamples = MutableStateFlow(emptyGpuHistory())
    val gpuSamples: StateFlow<List<GpuSample>> = _gpuSamples.asStateFlow()

    private val _memorySamples = MutableStateFlow(emptyMemoryHistory())
    val memorySamples: StateFlow<List<MemorySample>> = _memorySamples.asStateFlow()

    init {
        viewModelScope.launch {
            while (true) {
                _cpuSamples.value = (_cpuSamples.value + CpuMonitor.sample()).takeLast(MAX_SAMPLES)
                delay(SAMPLE_INTERVAL_MS)
            }
        }
        viewModelScope.launch {
            while (true) {
                _gpuSamples.value = (_gpuSamples.value + GpuMonitor.sample()).takeLast(MAX_SAMPLES)
                delay(SAMPLE_INTERVAL_MS)
            }
        }
        viewModelScope.launch {
            while (true) {
                _memorySamples.value =
                    (_memorySamples.value + MemoryMonitor.sample()).takeLast(MAX_SAMPLES)
                delay(SAMPLE_INTERVAL_MS)
            }
        }
    }

    /**
     * 冷启动占位：以 0 占用样本铺满整个历史窗口，折线图横坐标从第一帧起就是满刻度，
     * 真实采样从右端滑入，不会出现样本少时曲线拉伸、随后逐步压缩的效果。
     * 占位样本无核心列表（[CpuSample.coreFrequenciesKHz] 为空），核心表格在首个真实采样到达前不渲染。
     */
    private fun emptyCpuHistory(): List<CpuSample> = List(MAX_SAMPLES) {
        CpuSample(
            systemCpuPercent = 0f,
            coreUsagePercent = null,
            coreFrequenciesKHz = emptyList(),
            loadAverage1m = null,
            loadAverage5m = null,
            loadAverage15m = null,
        )
    }

    /** 冷启动占位：同上，GPU 占用 0、频率「不可用」。 */
    private fun emptyGpuHistory(): List<GpuSample> = List(MAX_SAMPLES) {
        GpuSample(gpuFrequencyHz = null, gpuUsagePercent = null)
    }

    /** 冷启动占位：内存占用 0 铺满窗口；ZRAM/Swap 未知时对应行在首个真实采样到达前不显示。 */
    private fun emptyMemoryHistory(): List<MemorySample> = List(MAX_SAMPLES) {
        MemorySample(
            totalBytes = null,
            usedPercent = 0f,
            zramUsedBytes = null,
            zramCapacityBytes = null,
            swapUsedBytes = null,
            swapTotalBytes = null,
        )
    }
}
