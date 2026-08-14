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
            UsageProgressRow(
                label = "内存占用",
                usedBytes = last?.usedBytes,
                totalBytes = last?.totalBytes,
                usedFraction = fraction(last?.usedBytes, last?.totalBytes),
            )
            zramUsage(last)?.let { (used, capacity) ->
                HorizontalDivider()
                UsageProgressRow(
                    label = "ZRAM 占用",
                    usedBytes = used,
                    totalBytes = capacity,
                    usedFraction = fraction(used, capacity),
                )
            }
            swapUsage(last)?.let { (used, total) ->
                HorizontalDivider()
                UsageProgressRow(
                    label = "Swap 占用",
                    usedBytes = used,
                    totalBytes = total,
                    usedFraction = fraction(used, total),
                )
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

/** 标签 + 「已用 / 总量」文本 + 进度条；来源不可用时显示「不可用」。 */
@Composable
private fun UsageProgressRow(label: String, usedBytes: Long?, totalBytes: Long?, usedFraction: Float?) {
    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = label,
                modifier = Modifier.weight(1f),
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                text = formatUsage(usedBytes, totalBytes),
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

/** ZRAM 已用与容量（字节）；无 ZRAM 设备或不可读返回 null（不显示该行）。 */
private fun zramUsage(last: MemorySample?): Pair<Long, Long>? {
    val used = last?.zramUsedBytes ?: return null
    val capacity = last?.zramCapacityBytes ?: return null
    if (capacity <= 0L) return null
    return used to capacity
}

/** Swap 已用与总量（字节）；无交换分区或不可读返回 null（不显示该行）。 */
private fun swapUsage(last: MemorySample?): Pair<Long, Long>? {
    val used = last?.swapUsedBytes ?: return null
    val total = last?.swapTotalBytes ?: return null
    if (total <= 0L) return null
    return used to total
}

/** 已用/总量比例（0..1）；任一不可用返回 null。 */
private fun fraction(usedBytes: Long?, totalBytes: Long?): Float? {
    if (usedBytes == null || totalBytes == null || totalBytes <= 0L) return null
    return (usedBytes.toFloat() / totalBytes).coerceIn(0f, 1f)
}

/** "8.4 GB / 12.0 GB"；任一不可用显示「不可用」。 */
private fun formatUsage(usedBytes: Long?, totalBytes: Long?): String {
    if (usedBytes == null || totalBytes == null || totalBytes <= 0L) return "不可用"
    return "${formatBytes(usedBytes)} / ${formatBytes(totalBytes)}"
}

/** 字节 → "12.0 GB"；不可用显示「不可用」。 */
private fun formatBytes(bytes: Long?): String {
    if (bytes == null || bytes <= 0L) return "不可用"
    return String.format(Locale.US, "%.1f GB", bytes / 1_073_741_824.0)
}

/** 预览用静态数据：12 GB 内存（已用约 9 GB）、ZRAM 6 GB、Swap 4 GB，占用确定性波动。 */
private fun previewSamples(): List<MemorySample> =
    List(MAX_SAMPLES) { s ->
        MemorySample(
            totalBytes = 12L * 1_073_741_824L,
            usedBytes = (9L * 1_073_741_824L * (0.6f + 0.2f * sin(s / 3f)).coerceIn(0f, 1f)).toLong(),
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
