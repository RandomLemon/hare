package com.randomlemon.hare.device

/**
 * 一次 GPU 采样：
 * - [gpuFrequencyHz]：GPU 当前频率（Hz）；来源不可读时为 null，UI 显示「不可用」；
 * - [gpuUsagePercent]：GPU 占用（0..100）；来源不可读时为 null，UI 显示 0% 占位。
 */
data class GpuSample(
    val gpuFrequencyHz: Long?,
    val gpuUsagePercent: Float?,
)
