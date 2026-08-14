package com.randomlemon.hare.ui

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.randomlemon.hare.device.CpuMonitor
import com.randomlemon.hare.device.CpuSample
import com.randomlemon.hare.device.GpuMonitor
import com.randomlemon.hare.device.GpuSample
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/** 采样间隔与历史窗口长度（约 20 秒），CPU/GPU 共用。 */
internal const val SAMPLE_INTERVAL_MS = 1_000L
internal const val MAX_SAMPLES = 20

/**
 * 首页 CPU/GPU 采样历史的宿主。
 *
 * 采样循环运行在 [viewModelScope]：ViewModel 在 Activity 重建（旋转等）时存活，
 * 折线图数据跨重建保留；切换底部页签只影响组合，不中断采样，返回首页时历史连续。
 */
class MonitorViewModel : ViewModel() {

    private val _cpuSamples = MutableStateFlow<List<CpuSample>>(emptyList())
    val cpuSamples: StateFlow<List<CpuSample>> = _cpuSamples.asStateFlow()

    private val _gpuSamples = MutableStateFlow<List<GpuSample>>(emptyList())
    val gpuSamples: StateFlow<List<GpuSample>> = _gpuSamples.asStateFlow()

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
    }
}
