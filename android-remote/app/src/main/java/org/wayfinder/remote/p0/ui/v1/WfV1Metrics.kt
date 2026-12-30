package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import java.math.BigDecimal
import java.math.RoundingMode
import java.text.NumberFormat
import java.time.Instant
import java.util.Locale
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.R

internal enum class WfDecimalUnit(val scale: Int, val resource: Int) {
    KB_PER_SECOND(3, R.string.wf_metric_kbps),
    MB_PER_SECOND(6, R.string.wf_metric_mbps),
    TRANSFER_GB(9, R.string.wf_metric_gb),
    MEMORY_MB(6, R.string.wf_metric_mb),
}

internal fun wfRateUnit(value: Long) =
    if (value >= 1_000_000L) WfDecimalUnit.MB_PER_SECOND else WfDecimalUnit.KB_PER_SECOND

internal fun wfDecimal(value: Long, unit: WfDecimalUnit, locale: Locale): String {
    require(value >= 0)
    val amount = BigDecimal.valueOf(value, unit.scale)
    return NumberFormat.getNumberInstance(locale).apply {
        isGroupingUsed = false
        roundingMode = RoundingMode.HALF_UP
        // Small nonzero values must remain distinguishable from measured zero.
        maximumFractionDigits = if (amount < BigDecimal.ONE || unit == WfDecimalUnit.KB_PER_SECOND) unit.scale else 2
    }.format(amount)
}

@Composable
private fun wfQuantity(value: Long?, unit: WfDecimalUnit): String {
    if (value == null || value < 0) return stringResource(R.string.wf_v1_unknown)
    val number = wfDecimal(value, unit, LocalConfiguration.current.locales[0])
    return stringResource(unit.resource, number)
}

@Composable
internal fun wfRate(value: Long?): String = wfQuantity(value, wfRateUnit(value ?: 0))

@Composable
internal fun wfTransferSize(value: Long?): String = wfQuantity(value, WfDecimalUnit.TRANSFER_GB)

@Composable
internal fun WfMetrics(overview: P2ReadSnapshot?, health: P2ReadSnapshot?, now: Instant) {
    val recent = listOfNotNull(overview, health).flatMap { it.rows }.filter { it.state == "available" }.map { it.details }
    val speed = recent.mapNotNull { details ->
        details.sampledAt?.let { WfRateSample(it, details.upBps, details.downBps) }
    }.filter { it.usable(now) }.maxByOrNull { it.at }
    val memory = recent.filter { details ->
        val time = details.memorySampledAt ?: details.sampledAt
        time != null && time <= now && time >= now.minusSeconds(60) && details.memoryBytes != null
    }.maxByOrNull { requireNotNull(it.memorySampledAt ?: it.sampledAt) }

    if (speed == null) Text(stringResource(R.string.wf_v1_metrics_absent))
    else WfRateCard(speed, now)

    Text(stringResource(R.string.wf_memory, wfQuantity(memory?.memoryBytes, WfDecimalUnit.MEMORY_MB)))
    val memoryTime = memory?.memorySampledAt ?: memory?.sampledAt
    if (memoryTime != null) {
        Text(stringResource(R.string.wf_memory_at, wfSampleAt(memoryTime)),
            color = LocalWfV1Palette.current.muted, style = MaterialTheme.typography.bodyMedium)
    }
}
