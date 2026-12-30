package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import java.time.Clock
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.R

private const val WINDOW_SECONDS = 60
private const val SAMPLE_MS = 1000L

// Only rates enter the transient window. No account, alias, or other row data is retained.
internal data class WfRateSample(val at: Instant, val up: Long?, val down: Long?) {
    fun usable(now: Instant): Boolean =
        at <= now && now.epochSecond - at.epochSecond in 0L until WINDOW_SECONDS.toLong() &&
            (up != null || down != null) && (up == null || up >= 0) && (down == null || down >= 0)
}

internal fun appendRateSample(
    prior: List<WfRateSample>, sample: WfRateSample?, now: Instant,
): List<WfRateSample> {
    if (sample == null || !sample.usable(now)) return emptyList()
    // Keep the last actual measurement in each second. Never fill a missing direction.
    return (prior + sample).filter { it.usable(now) }
        .sortedBy { it.at }.associateBy { it.at.epochSecond }.values.toList()
}

internal data class WfRatePoint(val at: Instant, val value: Long, val column: Int) {
    val x: Float get() = column.toFloat() / (WINDOW_SECONDS - 1)
    fun follows(previous: WfRatePoint) = column == previous.column + 1
}

internal data class WfRateSeries(
    val points: List<WfRatePoint>, val current: WfRatePoint?, val peak: WfRatePoint?,
) {
    fun height(point: WfRatePoint) = point.value.toFloat() / (peak?.value ?: 0L).coerceAtLeast(1L)
}

internal fun rateSeries(
    samples: List<WfRateSample>, now: Instant, direction: (WfRateSample) -> Long?,
): WfRateSeries {
    val visible = samples.filter { it.usable(now) }
    val points = visible.mapNotNull { sample ->
        val column = WINDOW_SECONDS - 1 - (now.epochSecond - sample.at.epochSecond).toInt()
        direction(sample)?.let { WfRatePoint(sample.at, it, column) }
    }
    val current = points.lastOrNull()?.takeIf { it.at == visible.lastOrNull()?.at }
    return WfRateSeries(points, current, points.asReversed().maxByOrNull { it.value })
}

internal fun wfSampleTime(at: Instant, zone: ZoneId, locale: Locale): String =
    DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT, FormatStyle.MEDIUM)
        .withLocale(locale).withZone(zone).format(at)

@Composable
internal fun wfSampleAt(at: Instant): String {
    val zone = ZoneId.systemDefault()
    val locale = LocalConfiguration.current.locales[0]
    return stringResource(R.string.wf_metric_time, wfSampleTime(at, zone, locale), zone.id)
}

private data class RateFrame(val now: Instant, val samples: List<WfRateSample>)

@Composable
internal fun WfRateCard(sample: WfRateSample, now: Instant, clock: Clock = Clock.systemUTC()) {
    val owner = LocalLifecycleOwner.current
    val latest by rememberUpdatedState(sample)
    var frame by remember(owner) { mutableStateOf(RateFrame(now, appendRateSample(emptyList(), sample, now))) }
    // The clock ages the display only. No polling, background drawing or saved history.
    LaunchedEffect(owner) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            try {
                while (true) {
                    delay(SAMPLE_MS)
                    val tick = clock.instant()
                    frame = RateFrame(tick, appendRateSample(frame.samples, latest, tick))
                }
            } finally {
                frame = RateFrame(clock.instant(), emptyList())
            }
        }
    }
    WfRatePlot(frame.samples, frame.now)
}

@Composable
internal fun WfRatePlot(samples: List<WfRateSample>, now: Instant) {
    if (samples.none { it.usable(now) }) {
        Text(stringResource(R.string.wf_v1_metrics_absent))
        return
    }
    val palette = LocalWfV1Palette.current
    WfRateLane(stringResource(R.string.wf_rate_download), palette.brandText, false,
        rateSeries(samples, now, WfRateSample::down))
    WfRateLane(stringResource(R.string.wf_rate_upload), palette.ink, true,
        rateSeries(samples, now, WfRateSample::up))
    Text(stringResource(R.string.wf_rate_window), color = palette.muted, style = MaterialTheme.typography.bodyMedium)
}

@Composable
private fun WfRateLane(label: String, color: Color, ring: Boolean, series: WfRateSeries) {
    val palette = LocalWfV1Palette.current
    val value = wfRate(series.current?.value)
    val current = series.current?.let {
        stringResource(R.string.wf_rate_current, value, wfSampleAt(it.at))
    } ?: stringResource(R.string.wf_rate_unavailable)
    val peak = series.peak?.let {
        stringResource(R.string.wf_rate_peak, wfRate(it.value), wfSampleAt(it.at))
    } ?: stringResource(R.string.wf_rate_peak_unknown)
    val count = pluralStringResource(R.plurals.wf_rate_points, series.points.size, series.points.size)
    val summary = stringResource(R.string.wf_rate_description, label, current, peak, count)
    Column(Modifier.fillMaxWidth().clearAndSetSemantics { contentDescription = summary },
        verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(stringResource(R.string.wf_rate_value, label, value), color = color,
            style = MaterialTheme.typography.headlineSmall)
        series.current?.let {
            Text(stringResource(R.string.wf_rate_at, wfSampleAt(it.at)), color = palette.muted,
                style = MaterialTheme.typography.bodyMedium)
        }
        if (series.points.isNotEmpty()) {
            Canvas(Modifier.fillMaxWidth().height(64.dp)) {
                val pad = 4.dp.toPx()
                val width = (size.width - 2 * pad).coerceAtLeast(0f)
                val height = size.height - 2 * pad
                fun position(point: WfRatePoint) = Offset(pad + width * point.x, pad + height * (1f - series.height(point)))
                for (index in 0..4) {
                    val x = pad + width * index / 4f
                    drawLine(palette.line, Offset(x, pad), Offset(x, pad + height), 1.dp.toPx())
                }
                series.points.zipWithNext { a, b ->
                    if (b.follows(a)) drawLine(color, position(a), position(b), 2.dp.toPx(), StrokeCap.Round)
                }
                for (point in series.points) {
                    if (ring) drawCircle(color, 2.dp.toPx(), position(point), style = Stroke(1.5.dp.toPx()))
                    else drawCircle(color, 2.dp.toPx(), position(point))
                }
            }
            Text(peak, color = palette.sub, style = MaterialTheme.typography.bodyMedium)
        }
    }
}
