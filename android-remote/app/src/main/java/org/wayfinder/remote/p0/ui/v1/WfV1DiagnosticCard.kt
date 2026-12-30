package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import org.wayfinder.remote.p0.ActiveDiagnosticUiPhase
import org.wayfinder.remote.p0.ActiveDiagnosticUiView
import org.wayfinder.remote.p0.FixedDiagnosticPhase
import org.wayfinder.remote.p0.FixedDiagnosticView
import org.wayfinder.remote.p0.ProductDiagnosticResult
import org.wayfinder.remote.p0.R

internal enum class WfDiagnosticIntent { START, STOP_WAITING }

internal data class WfDiagnosticSummary(
    @get:StringRes val text: Int,
    val action: WfDiagnosticIntent? = WfDiagnosticIntent.START,
    val reading: ProductDiagnosticResult? = null,
)

internal fun wfActiveDiagnosticSummary(view: ActiveDiagnosticUiView): WfDiagnosticSummary? = when (view.phase) {
    ActiveDiagnosticUiPhase.HIDDEN -> null
    ActiveDiagnosticUiPhase.READY -> WfDiagnosticSummary(R.string.wf_active_diagnostic_ready)
    ActiveDiagnosticUiPhase.WAITING -> WfDiagnosticSummary(R.string.wf_active_diagnostic_waiting, WfDiagnosticIntent.STOP_WAITING)
    ActiveDiagnosticUiPhase.CANCELLED -> WfDiagnosticSummary(R.string.wf_active_diagnostic_cancelled)
    ActiveDiagnosticUiPhase.TIMED_OUT -> WfDiagnosticSummary(R.string.wf_active_diagnostic_timeout)
    ActiveDiagnosticUiPhase.EXPIRED -> WfDiagnosticSummary(R.string.wf_active_diagnostic_expired)
    ActiveDiagnosticUiPhase.REJECTED -> WfDiagnosticSummary(R.string.wf_active_diagnostic_rejected, action = null)
    ActiveDiagnosticUiPhase.FAILED -> WfDiagnosticSummary(R.string.wf_active_diagnostic_failed)
    ActiveDiagnosticUiPhase.OBSERVED -> view.result?.let {
        WfDiagnosticSummary(R.string.wf_active_diagnostic_result, reading = it)
    } ?: WfDiagnosticSummary(R.string.wf_active_diagnostic_failed)
}

internal fun wfFixedDiagnosticSummary(view: FixedDiagnosticView): WfDiagnosticSummary? = when (view.phase) {
    FixedDiagnosticPhase.UNAVAILABLE -> null
    FixedDiagnosticPhase.READY -> WfDiagnosticSummary(R.string.wf_diagnostic_fixed_ready)
    FixedDiagnosticPhase.WAITING -> WfDiagnosticSummary(R.string.wf_active_diagnostic_waiting, WfDiagnosticIntent.STOP_WAITING)
    FixedDiagnosticPhase.CANCELLED -> WfDiagnosticSummary(R.string.wf_active_diagnostic_cancelled)
    FixedDiagnosticPhase.TIMED_OUT -> WfDiagnosticSummary(R.string.wf_active_diagnostic_timeout)
    FixedDiagnosticPhase.NOT_OBSERVED -> WfDiagnosticSummary(R.string.wf_diagnostic_fixed_missing)
    FixedDiagnosticPhase.OBSERVED -> when {
        view.delayMs == null -> WfDiagnosticSummary(R.string.wf_diagnostic_fixed_missing)
        view.sampledAt == null -> WfDiagnosticSummary(R.string.wf_diagnostic_time_unknown)
        else -> WfDiagnosticSummary(R.string.wf_active_diagnostic_result,
            reading = ProductDiagnosticResult(view.delayMs, view.sampledAt))
    }
}

internal fun wfDiagnosticTime(sampledAt: Instant, locale: Locale, zone: ZoneId): String =
    DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM).withLocale(locale).withZone(zone).format(sampledAt)

/** Display only. No polling, probe creation, or implicit restart on grant changes. */
@Composable
internal fun WfDiagnosticCard(
    @StringRes title: Int, @StringRes start: Int, state: WfDiagnosticSummary,
    target: String? = null, send: (WfDiagnosticIntent) -> Unit,
) {
    val waiting = state.action == WfDiagnosticIntent.STOP_WAITING
    val stage = rememberWfV1WaitStage(waiting, title.toLong())
    val reading = state.reading
    val message = when {
        reading != null -> {
            val zone = ZoneId.systemDefault()
            val time = wfDiagnosticTime(reading.sampledAt, LocalConfiguration.current.locales[0], zone)
            stringResource(state.text, wfWholeNumber(reading.delayMs), time, wfIsolated(zone.id))
        }
        stage == WfV1WaitStage.EXPLAIN -> stringResource(R.string.wf_diagnostic_wait_long)
        else -> stringResource(state.text)
    }
    WfContentCard {
        WfSectionTitle(title)
        if (target != null) Text(target, style = MaterialTheme.typography.titleMedium)
        Text(message, Modifier.semantics { liveRegion = LiveRegionMode.Polite },
            color = if (reading == null) LocalWfV1Palette.current.sub else LocalWfV1Palette.current.ink)
        when (state.action) {
            WfDiagnosticIntent.START -> WfAction(start, primary = false) { send(WfDiagnosticIntent.START) }
            WfDiagnosticIntent.STOP_WAITING -> WfAction(R.string.wf_active_diagnostic_cancel, primary = false) {
                send(WfDiagnosticIntent.STOP_WAITING)
            }
            null -> Unit
        }
    }
}
