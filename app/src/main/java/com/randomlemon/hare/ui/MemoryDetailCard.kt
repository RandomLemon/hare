package com.randomlemon.hare.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Card
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.randomlemon.hare.device.MemorySample
import com.randomlemon.hare.ui.theme.HareTheme
import java.util.Locale
import kotlin.math.sin

/**
 * 内存详情卡片：首行内存大小，次行内存占用进度条；
 * 存在 ZRAM / Swap 时分别在第三、四行以进度条显示占用。
 */
@Composable
fun MemoryDetailCard(samples: List<MemorySample>, modifier: Modifier = Modifier) {
    MemoryDetailCardContent(samples = samples, modifier = modifier)
}

@Composable
private fun MemoryDetailCardContent(samples: List<MemorySample>, modifier: Modifier = Modifier) {
    val last = samples.lastOrNull()
    Card(modifier = modifier.fillMaxWidth()) {
        Column {
            MemorySizeRow(totalBytes = last?.totalBytes)
            HorizontalDivider()
            UsageProgressRow(label = "内存占用", usedFraction = last?.usedPercent?.let { it / 100f })
            zramFraction(last)?.let {
                HorizontalDivider()
                UsageProgressRow(label = "ZRAM 占用", usedFraction = it)
            }
            swapFraction(last)?.let {
                HorizontalDivider()
                UsageProgressRow(label = "Swap 占用", usedFraction = it)
            }
        }
    }
}

@Composable
private fun MemorySizeRow(totalBytes: Long?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = "内存大小",
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = formatBytes(totalBytes),
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
        )
    }
}

/** 标签 + 当前百分比 + 进度条；来源不可用时显示 0% 占位（与 CPU/GPU 卡片一致）。 */
@Composable
private fun UsageProgressRow(label: String, usedFraction: Float?) {
    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = label,
                modifier = Modifier.weight(1f),
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                text = usedFraction?.let { String.format(Locale.US, "%.1f%%", it * 100f) } ?: "0.0%",
                style = MaterialTheme.typography.bodyLarge,
                fontWeight = FontWeight.Medium,
            )
        }
        Spacer(modifier = Modifier.height(6.dp))
        LinearProgressIndicator(
            progress = { usedFraction ?: 0f },
            modifier = Modifier.fillMaxWidth().height(6.dp),
        )
    }
}

/** ZRAM 占用比例；无 ZRAM 设备或不可读返回 null（不显示该行）。 */
private fun zramFraction(last: MemorySample?): Float? {
    val used = last?.zramUsedBytes ?: return null
    val capacity = last.zramCapacityBytes ?: return null
    if (capacity <= 0L) return null
    return (used.toFloat() / capacity).coerceIn(0f, 1f)
}

/** Swap 占用比例；无交换分区或不可读返回 null（不显示该行）。 */
private fun swapFraction(last: MemorySample?): Float? {
    val used = last?.swapUsedBytes ?: return null
    val total = last.swapTotalBytes ?: return null
    if (total <= 0L) return null
    return (used.toFloat() / total).coerceIn(0f, 1f)
}

/** 字节 → "12.0 GB"；不可用显示「不可用」。 */
private fun formatBytes(bytes: Long?): String {
    if (bytes == null || bytes <= 0L) return "不可用"
    return String.format(Locale.US, "%.1f GB", bytes / 1_073_741_824.0)
}

/** 预览用静态数据：12 GB 内存、ZRAM 6 GB、Swap 4 GB，占用确定性波动。 */
private fun previewSamples(): List<MemorySample> =
    List(MAX_SAMPLES) { s ->
        MemorySample(
            totalBytes = 12L * 1_073_741_824L,
            usedPercent = (55f + 15f * sin(s / 3f)).coerceIn(0f, 100f),
            zramUsedBytes = (2L * 1_073_741_824L * (0.4f + 0.1f * sin(s / 4f)).coerceIn(0f, 1f)).toLong(),
            zramCapacityBytes = 6L * 1_073_741_824L,
            swapUsedBytes = (2L * 1_073_741_824L * (0.5f + 0.2f * sin(s / 5f)).coerceIn(0f, 1f)).toLong(),
            swapTotalBytes = 4L * 1_073_741_824L,
        )
    }

@Preview(showBackground = true)
@Composable
private fun MemoryDetailCardPreview() {
    HareTheme {
        Box(modifier = Modifier.padding(16.dp)) {
            MemoryDetailCard(samples = previewSamples())
        }
    }
}
