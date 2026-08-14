package com.randomlemon.hare.device

/**
 * 一次内存采样：
 * - [totalBytes]：物理内存总量（字节）；
 * - [usedPercent]：内存占用（0..100），(总量 - 可用) / 总量；
 * - [zramUsedBytes]/[zramCapacityBytes]：ZRAM 已压缩占用与容量（字节）；无 ZRAM 设备时为 null；
 * - [swapUsedBytes]/[swapTotalBytes]：Swap 已用与总量（字节）；无交换分区时为 null。
 *
 * 来源不可读时对应字段为 null，UI 显示「不可用」/ 隐藏对应行，不抛异常。
 */
data class MemorySample(
    val totalBytes: Long?,
    val usedPercent: Float?,
    val zramUsedBytes: Long?,
    val zramCapacityBytes: Long?,
    val swapUsedBytes: Long?,
    val swapTotalBytes: Long?,
)
