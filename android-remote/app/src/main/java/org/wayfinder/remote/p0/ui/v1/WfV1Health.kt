package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.P0ReadPhase
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.ProductKernel
import org.wayfinder.remote.p0.ProductReadGap
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.currentGuards
import org.wayfinder.remote.p0.currentKernel
import org.wayfinder.remote.p0.currentPanel
import org.wayfinder.remote.p0.productObservationFresh

/** Wake only at observation boundaries. Recomposition does not request network access. */
@Composable
internal fun wfEvidenceTime(pages: Map<P2Capability, P2ReadSnapshot>): Instant {
    var now by remember(pages) { mutableStateOf(Instant.now()) }
    LaunchedEffect(pages) {
        now = Instant.now()
        for (expiry in wfV1ViewExpiries(pages.values, now)) {
            while (now.isBefore(expiry)) {
                delay(Duration.between(now, expiry).toMillis().coerceAtLeast(0) + 1)
                now = Instant.now()
            }
        }
    }
    return maxOf(now, Instant.now())
}

internal data class WfHealthFact(
    @get:StringRes val value: Int,
    @get:StringRes val source: Int,
    val observedAt: Instant?,
)

internal data class WfHealthUiState(
    val connection: WfHealthFact, val panel: WfHealthFact, val kernel: WfHealthFact,
    val exits: Pair<Int, Int>?, val protection: Pair<Int, Int>?, val strictAt: Instant?,
    val lastSync: Instant?, val interrupted: Boolean, val staleCard: Boolean, @get:StringRes val attention: Int?,
)

/** The panel probe, kernel sample and last authenticated management read describe different systems. */
internal fun wfHealthUiState(
    phase: P0ReadPhase, interruption: ProductReadGap?, overview: P2ReadSnapshot?,
    health: P2ReadSnapshot?, strict: P2ReadSnapshot?, lastSync: Instant?, now: Instant,
): WfHealthUiState {
    val live = interruption == null && phase == P0ReadPhase.READ_COMPLETE
    val last = lastSync?.takeIf { it <= now }
    val fresh = live && last != null && last >= now.minusSeconds(300)
    val connection = when {
        interruption == ProductReadGap.DISCONNECTED || phase == P0ReadPhase.INTERRUPTED -> R.string.wf_v1_offline
        interruption != null -> R.string.wf_health_rechecking
        fresh -> R.string.wf_health_read_complete
        else -> R.string.wf_v1_not_loaded
    }
    val sample = wfV1Current(health, P2Capability.HEALTH, live, now)?.takeIf { it.at <= now }
    val panel = sample?.currentPanel(now)
    val panelState = when {
        panel?.responding == true -> R.string.wf_health_responding
        sample?.productGrants?.snapshotEvidence == true -> R.string.wf_health_panel_unverified
        else -> R.string.wf_v1_unknown
    }
    val core = sample ?: wfV1Current(overview, P2Capability.OVERVIEW, live, now)?.takeIf { it.at <= now }
    val kernel = when (core?.currentKernel(now)) {
        ProductKernel.AVAILABLE -> R.string.wf_health_running
        ProductKernel.UNAVAILABLE -> R.string.wf_health_stopped
        else -> R.string.wf_v1_unknown
    }
    val terminals = wfV1Current(strict, P2Capability.STRICT, live, now)
        ?.takeIf { it.at <= now && it.rows.isNotEmpty() }
    val guards = terminals?.let { packet ->
        packet.rows.count { it.currentGuards(packet.at, now)?.intact == true } to packet.rows.size
    }
    val attention = when {
        terminals == null -> null
        terminals.rows.any { it.details.failedHop != null && it.details.failedHop == it.details.hops.size &&
            productObservationFresh(it.lastChecked, terminals.at, now) } -> R.string.wf_health_exit_alert
        guards != null && guards.first < guards.second -> R.string.wf_health_guard_alert
        terminals.rows.any { it.state == "blocked" } -> R.string.wf_health_blocked_alert
        else -> null
    }
    return WfHealthUiState(
        WfHealthFact(connection, R.string.wf_health_source_service, last),
        WfHealthFact(panelState, R.string.wf_health_source_panel, panel?.at),
        WfHealthFact(kernel, if (core?.action == P2Capability.OVERVIEW) R.string.wf_health_source_overview
            else R.string.wf_health_source_kernel,
            core?.rows?.mapNotNull { it.lastChecked }?.minOrNull()?.takeIf { kernel != R.string.wf_v1_unknown }),
        wfV1VerifiedCount(terminals, now), guards, terminals?.at, last, !live, !fresh, attention,
    )
}

@Composable
private fun WfObservedStatus(@StringRes label: Int, fact: WfHealthFact) {
    val unknown = stringResource(R.string.wf_v1_unknown)
    Column(Modifier.fillMaxWidth().semantics(mergeDescendants = true) {},
        verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
        WfFieldValue(label, stringResource(fact.value))
        Text(stringResource(R.string.wf_health_status_line, stringResource(fact.source),
            fact.observedAt?.let { wfTime(it) } ?: unknown), style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
internal fun WfHomeHealth(state: WfHealthUiState, showDiagnostics: () -> Unit) {
    val unknown = stringResource(R.string.wf_v1_unknown)
    val summary = listOfNotNull(
        stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_v1_path), stringResource(state.connection.value)),
        stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_v1_local_panel), stringResource(state.panel.value)),
        stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_v1_core), stringResource(state.kernel.value)),
        state.exits?.let { stringResource(R.string.wf_health_exits, it.first, it.second) }
            ?: stringResource(R.string.wf_health_no_verified_count),
        state.attention?.let { stringResource(it) },
        stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_v1_last_sync),
            state.lastSync?.let { wfTime(it) } ?: unknown),
    ).joinToString("\n")
    WfHero(R.string.wf_v1_status, R.string.wf_health_inspect, detail = summary,
        stale = state.staleCard, onClick = showDiagnostics)
}

@Composable
internal fun WfHealthDiagnostics(
    state: WfHealthUiState, overview: P2ReadSnapshot?, health: P2ReadSnapshot?, now: Instant, offered: Boolean,
) {
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_diagnose)
        Text(stringResource(R.string.wf_v1_diagnostics_read_only))
        if (!offered) Text(stringResource(R.string.wf_v1_diagnostics_no_health_grant))
        WfObservedStatus(R.string.wf_v1_path, state.connection)
        WfObservedStatus(R.string.wf_v1_local_panel, state.panel)
        if (state.panel.value == R.string.wf_health_panel_unverified)
            Text(stringResource(R.string.wf_health_panel_explain))
        WfObservedStatus(R.string.wf_v1_core, state.kernel)
        state.protection?.let { (intact, total) ->
            WfFieldValue(R.string.wf_v1_protected, stringResource(R.string.wf_health_guards, intact, total))
            Text(stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_health_source_guards),
                wfTime(state.strictAt)), style = MaterialTheme.typography.bodySmall)
        }
    }
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_metrics)
        if (state.interrupted) Text(stringResource(R.string.wf_health_no_live))
        else {
            Text(stringResource(R.string.wf_health_source_metrics), style = MaterialTheme.typography.bodySmall)
            WfMetrics(overview, health, now)
        }
    }
}

@Composable
internal fun WfTerminalEvidence(row: P2Row, snapshotAt: Instant, now: Instant, live: Boolean) {
    val current = live && productObservationFresh(row.lastChecked, snapshotAt, now)
    Text(stringResource(terminalOnlineLabel(row, current)))
    val guards = row.currentGuards(snapshotAt, now).takeIf { current }
    @Composable fun label(value: Boolean?) = stringResource(when (value) {
        true -> R.string.wf_health_pass
        false -> R.string.wf_health_fail
        null -> R.string.wf_v1_unknown
    })
    WfFieldValue(R.string.wf_health_global_guard, label(guards?.global))
    WfFieldValue(R.string.wf_health_resident_guard, label(guards?.resident))
    if (guards?.intact != true) Text(stringResource(R.string.wf_health_wait_guards))
    else if (row.state == "ready" && wfV1Evidence(row, P2Capability.STRICT, snapshotAt, now, live) != WfV1Evidence.VERIFIED)
        Text(stringResource(R.string.wf_health_exit_wait))
    if (current && row.details.failedHop != null && row.details.failedHop == row.details.hops.size)
        Text(stringResource(R.string.wf_health_last_hop_failed))
}
