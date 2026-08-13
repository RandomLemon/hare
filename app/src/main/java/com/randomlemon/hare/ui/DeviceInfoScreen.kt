package com.randomlemon.hare.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Build
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Phone
import androidx.compose.material3.Card
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.randomlemon.hare.device.DeviceInfo
import com.randomlemon.hare.device.DeviceInfoLoader
import com.randomlemon.hare.ui.theme.HareTheme

/** 设备信息卡片：手机型号 / CPU 型号 / 内存容量 / 显卡型号。 */
@Composable
fun DeviceInfoCard(modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val info by produceState<DeviceInfo?>(initialValue = null) {
        value = DeviceInfoLoader.load(context)
    }
    // 加载完成前先渲染完整卡片，各字段值显示「加载中」，读取完成后替换为真实值。
    val deviceInfo = info ?: DeviceInfo(
        phoneModel = "加载中",
        cpuModel = "加载中",
        ramCapacity = "加载中",
        gpuModel = "加载中",
    )
    Card(modifier = modifier.fillMaxWidth()) {
        Column {
            InfoRow(Icons.Filled.Phone, "手机型号", deviceInfo.phoneModel)
            HorizontalDivider()
            InfoRow(Icons.Filled.Build, "CPU 型号", deviceInfo.cpuModel)
            HorizontalDivider()
            InfoRow(Icons.Filled.Info, "内存容量", deviceInfo.ramCapacity)
            HorizontalDivider()
            InfoRow(Icons.Filled.Info, "显卡型号", deviceInfo.gpuModel)
        }
    }
}

@Composable
private fun InfoRow(icon: ImageVector, label: String, value: String) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(imageVector = icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
        Spacer(modifier = Modifier.width(16.dp))
        Text(
            text = label,
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = value,
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
            textAlign = TextAlign.End,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Preview(showBackground = true)
@Composable
private fun DeviceInfoCardPreview() {
    HareTheme {
        Box(modifier = Modifier.padding(16.dp)) {
            DeviceInfoCard()
        }
    }
}
