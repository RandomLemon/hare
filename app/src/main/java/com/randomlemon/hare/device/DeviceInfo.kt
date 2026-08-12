package com.randomlemon.hare.device

/** 设备硬件信息，值已格式化为展示字符串；读取失败的字段为 "未知"。 */
data class DeviceInfo(
    val phoneModel: String,
    val cpuModel: String,
    val ramCapacity: String,
    val ramFrequency: String,
)
