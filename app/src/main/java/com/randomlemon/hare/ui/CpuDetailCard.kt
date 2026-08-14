package com.randomlemon.hare.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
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
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.randomlemon.hare.device.CpuMonitor
import com.randomlemon.hare.device.CpuSample
import com.randomlemon.hare.ui.theme.HareTheme
import java.util.Locale
import kotlin.math.sin
import kotlinx.coroutines.delay

/** 采样间隔与历史窗口长度（约 20 秒）。 */
private const val SAMPLE_INTERVAL_MS = 1_000L
private const val MAX_SAMPLES = 20

/** 表格每行最多显示的核心数。 */
private const val MAX_CORES_PER_ROW = 4

/**
 * 常驻 CPU 采样历史。挂在首页所在层（[MainScreen]），切换底部页签不销毁，
 * 返回首页时折线图数据保留并持续滚动。
 */
@Composable
fun rememberCpuSamples(): State<List<CpuSample>> = produceState(initialValue = emptyList()) {
    while (true) {
        value = (value + CpuMonitor.sample()).takeLast(MAX_SAMPLES)
        delay(SAMPLE_INTERVAL_MS)
    }
}

/** CPU 详情卡片：首行整机 CPU 占用，次行系统负载（1/5/15 分钟，root 直读），下方表格内为每个核心的占用折线图（每行至多 4 核）。 */
@Composable
fun CpuDetailCard(samples: List<CpuSample>, modifier: Modifier = Modifier) {
    CpuDetailCardContent(samples = samples, modifier = modifier)
}

@Composable
private fun CpuDetailCardContent(samples: List<CpuSample>, modifier: Modifier = Modifier) {
    Card(modifier = modifier.fillMaxWidth()) {
        Column {
            SystemCpuRow(systemCpuPercent = samples.lastOrNull()?.systemCpuPercent)
            HorizontalDivider()
            SystemLoadRow(
                loadAverage1m = samples.lastOrNull()?.loadAverage1m,
                loadAverage5m = samples.lastOrNull()?.loadAverage5m,
                loadAverage15m = samples.lastOrNull()?.loadAverage15m,
            )
            HorizontalDivider()
            CoreFrequencyGrid(samples = samples)
        }
    }
}

@Composable
private fun SystemCpuRow(systemCpuPercent: Float?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = "整机 CPU 占用",
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = systemCpuPercent?.let { String.format(Locale.US, "%.1f%%", it) } ?: "不可用",
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
        )
    }
}

@Composable
private fun SystemLoadRow(loadAverage1m: Float?, loadAverage5m: Float?, loadAverage15m: Float?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = "系统负载（1/5/15 分钟）",
            modifier = Modifier.weight(1f),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = if (loadAverage1m != null && loadAverage5m != null && loadAverage15m != null) {
                String.format(
                    Locale.US, "%.2f / %.2f / %.2f", loadAverage1m, loadAverage5m, loadAverage15m,
                )
            } else {
                "不可用"
            },
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = FontWeight.Medium,
        )
    }
}

/** 核心占用表格：每行至多 [MAX_CORES_PER_ROW] 个单元格，各含该核心占用历史的折线图（0..100）；占用来源不可用时显示 0% 占位。 */
@Composable
private fun CoreFrequencyGrid(samples: List<CpuSample>) {
    val last = samples.lastOrNull() ?: return
    val coreCount = last.coreFrequenciesKHz.size
    if (coreCount == 0) return
    val usage = last.coreUsagePercent
    Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)) {
        (0 until coreCount).chunked(MAX_CORES_PER_ROW).forEach { rowCores ->
            Row(modifier = Modifier.fillMaxWidth()) {
                rowCores.forEach { coreIndex ->
                    CoreSparklineCell(
                        label = "CPU$coreIndex",
                        usagePercent = usage?.getOrNull(coreIndex),
                        series = samples.map { it.coreUsagePercent?.getOrNull(coreIndex) ?: 0f },
                        maxValue = 100f,
                        modifier = Modifier.weight(1f),
                    )
                }
                repeat(MAX_CORES_PER_ROW - rowCores.size) {
                    Spacer(modifier = Modifier.weight(1f))
                }
            }
        }
    }
}

@Composable
private fun CoreSparklineCell(
    label: String,
    usagePercent: Float?,
    series: List<Float>,
    maxValue: Float,
    modifier: Modifier = Modifier,
) {
    Column(modifier = modifier.padding(4.dp)) {
        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Spacer(modifier = Modifier.weight(1f))
            Text(
                text = usagePercent?.let { String.format(Locale.US, "%.1f%%", it) } ?: "0.0%",
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Sparkline(series = series, maxValue = maxValue, modifier = Modifier.fillMaxWidth().height(48.dp))
    }
}

/** 0..[maxValue] 刻度的折线图；maxValue 为 0 时绘制在底部。CPU/GPU 卡片共用。 */
@Composable
internal fun Sparkline(series: List<Float>, maxValue: Float, modifier: Modifier = Modifier) {
    val color = MaterialTheme.colorScheme.primary
    Canvas(modifier = modifier) {
        if (series.size < 2) return@Canvas
        val stroke = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round)
        val stepX = size.width / (series.size - 1)
        val path = Path()
        series.forEachIndexed { i, v ->
            val x = stepX * i
            val ratio = if (maxValue > 0f) (v / maxValue).coerceIn(0f, 1f) else 0f
            val y = size.height * (1f - ratio)
            if (i == 0) path.moveTo(x, y) else path.lineTo(x, y)
        }
        drawPath(path = path, color = color, style = stroke)
    }
}

/** 预览用静态数据：10 个核心、[MAX_SAMPLES] 个采样点，频率在 0.3–2.8 GHz 间波动（确定性，无随机）。 */
private fun previewSamples(): List<CpuSample> {
    val minFreq = 300_000L
    val maxFreq = 2_800_000L
    return List(MAX_SAMPLES) { s ->
        CpuSample(
            systemCpuPercent = (25f + 15f * sin(s / 2f)).coerceIn(0f, 100f),
            coreUsagePercent = List(10) { c ->
                (20f + 30f * sin(s / 2.5f + c * 0.8f)).coerceIn(0f, 100f)
            },
            coreFrequenciesKHz = List(10) { c ->
                val base = minFreq + (maxFreq - minFreq) * (c % 4) / 4f
                val wave = (maxFreq - minFreq) / 5f * sin(s / 2.5f + c * 0.8f)
                (base + wave).toLong().coerceIn(minFreq, maxFreq)
            },
            loadAverage1m = (0.8f + 0.5f * sin(s / 3f)).coerceAtLeast(0f),
            loadAverage5m = (0.9f + 0.3f * sin(s / 4f)).coerceAtLeast(0f),
            loadAverage15m = (1.0f + 0.2f * sin(s / 5f)).coerceAtLeast(0f),
        )
    }
}

@Preview(showBackground = true)
@Composable
private fun CpuDetailCardPreview() {
    HareTheme {
        Box(modifier = Modifier.padding(16.dp)) {
            CpuDetailCardContent(samples = previewSamples())
        }
    }
}
