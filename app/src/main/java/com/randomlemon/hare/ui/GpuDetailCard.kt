package com.randomlemon.hare.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Card
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.randomlemon.hare.device.DeviceInfoLoader
import com.randomlemon.hare.device.GpuMonitor
import com.randomlemon.hare.device.GpuSample
import com.randomlemon.hare.ui.theme.HareTheme
import java.util.Locale
import kotlin.math.sin
import kotlinx.coroutines.delay

/** 采样间隔与历史窗口长度（约 20 秒），与 CPU 卡片一致。 */
private const val SAMPLE_INTERVAL_MS = 1_000L
private const val MAX_SAMPLES = 20

/**
 * 常驻 GPU 采样历史。挂在首页所在层（[MainScreen]），切换底部页签不销毁，
 * 返回首页时折线图数据保留并持续滚动。
 */
@Composable
fun rememberGpuSamples(): State<List<GpuSample>> = produceState(initialValue = emptyList()) {
    while (true) {
        value = (value + GpuMonitor.sample()).takeLast(MAX_SAMPLES)
        delay(SAMPLE_INTERVAL_MS)
    }
}

/** GPU 详情卡片：首行 GPU 名称与当前频率，下方 GPU 占用率折线图（0..100）。 */
@Composable
fun GpuDetailCard(samples: List<GpuSample>, modifier: Modifier = Modifier) {
    val gpuModel by produceState(initialValue = "加载中") {
        value = DeviceInfoLoader.loadGpuModel()
    }
    GpuDetailCardContent(gpuModel = gpuModel, samples = samples, modifier = modifier)
}

@Composable
private fun GpuDetailCardContent(gpuModel: String, samples: List<GpuSample>, modifier: Modifier = Modifier) {
    Card(modifier = modifier.fillMaxWidth()) {
        Column {
            GpuInfoRow(gpuModel = gpuModel, frequencyHz = samples.lastOrNull()?.gpuFrequencyHz)
            HorizontalDivider()
            GpuUsageRow(usagePercent = samples.lastOrNull()?.gpuUsagePercent)
            Sparkline(
                series = samples.map { it.gpuUsagePercent ?: 0f },
                maxValue = 100f,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 16.dp, end = 16.dp, bottom = 16.dp)
                    .height(80.dp),
            )
        }
    }
}

/** 首行：GPU 名称（左，超长省略）与当前频率（右）。 */
@Composable
private fun GpuInfoRow(gpuModel: String, frequencyHz: Long?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = gpuModel,
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Spacer(modifier = Modifier.width(16.dp))
        Text(
            text = formatFrequency(frequencyHz),
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
        )
    }
}

/** 占用标题行：当前 GPU 占用；来源不可用时显示 0% 占位（与 CPU 卡片一致）。 */
@Composable
private fun GpuUsageRow(usagePercent: Float?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = "GPU 占用率",
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = usagePercent?.let { String.format(Locale.US, "%.1f%%", it) } ?: "0.0%",
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
        )
    }
}

/** Hz → "903 MHz" / "1.50 GHz"；不可用或非法值显示「不可用」。 */
private fun formatFrequency(frequencyHz: Long?): String {
    if (frequencyHz == null || frequencyHz <= 0L) return "不可用"
    return if (frequencyHz >= 1_000_000_000L) {
        String.format(Locale.US, "%.2f GHz", frequencyHz / 1_000_000_000.0)
    } else {
        String.format(Locale.US, "%d MHz", frequencyHz / 1_000_000L)
    }
}

/** 预览用静态数据：占用在 5%–95% 间波动，频率 903 MHz 上下浮动（确定性，无随机）。 */
private fun previewSamples(): List<GpuSample> =
    List(MAX_SAMPLES) { s ->
        GpuSample(
            gpuFrequencyHz = (903_000_000L + (60_000_000L * sin(s / 3f)).toLong())
                .coerceAtLeast(300_000_000L),
            gpuUsagePercent = (45f + 35f * sin(s / 2.5f)).coerceIn(5f, 95f),
        )
    }

@Preview(showBackground = true)
@Composable
private fun GpuDetailCardPreview() {
    HareTheme {
        Box(modifier = Modifier.padding(16.dp)) {
            GpuDetailCardContent(gpuModel = "Adreno 750", samples = previewSamples())
        }
    }
}
