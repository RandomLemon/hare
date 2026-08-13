package com.randomlemon.hare.device

/**
 * 一次 CPU 采样：
 * - [systemCpuPercent]：整机 CPU 占用（0..100）。root 直读 /proc/stat 精确计算；无 root 时
 *   由 cpuidle 估算，平台无 cpuidle 数据（如模拟器内核）时为 null，UI 显示「不可用」；
 * - [coreUsagePercent]：各核心占用（0..100，顺序对应 CPU0..N）；与整机占用同源，不可用时为 null；
 * - [coreFrequenciesKHz]：各核心当前频率（kHz，顺序对应 CPU0..N）；
 * - [loadAverage1m/5m/15m]：系统负载（1/5/15 分钟均值），仅 root 可读 /proc/loadavg，
 *   无 root 或读取失败时为 null。
 *
 * 占用来源可读但尚无历史差值（首次采样）时，[systemCpuPercent]/[coreUsagePercent] 以 0.0% 占位；
 * null 表示来源不可用（UI 同样显示 0% 占位，不显示频率）。
 */
data class CpuSample(
    val systemCpuPercent: Float?,
    val coreUsagePercent: List<Float>?,
    val coreFrequenciesKHz: List<Long>,
    val loadAverage1m: Float?,
    val loadAverage5m: Float?,
    val loadAverage15m: Float?,
)
