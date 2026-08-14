package com.randomlemon.hare.device

/**
 * 一次内存采样：
 * - [totalBytes]：物理内存总量（字节）；
 * - [usedBytes]：内存已用（字节），总量 - 可用；
 * - [zramUsedBytes]/[zramCapacityBytes]：ZRAM 已用与容量（字节）；zram 用作 swap 时为交换视图
 *   （与 /proc/swaps 一致），否则为压缩后占用；无 ZRAM 设备时为 null；
 * - [swapUsedBytes]/[swapTotalBytes]：Swap 已用与总量（字节）；无交换分区、或 swap 由 zram
 *   提供（与 ZRAM 行重复）时为 null。
 *
 * 来源不可读时对应字段为 null，UI 显示「不可用」/ 隐藏对应行，不抛异常。
 */
data class MemorySample(
    val totalBytes: Long?,
    val usedBytes: Long?,
    val zramUsedBytes: Long?,
    val zramCapacityBytes: Long?,
    val swapUsedBytes: Long?,
    val swapTotalBytes: Long?,
)
