package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import java.time.Instant
import org.wayfinder.remote.p0.ActiveDiagnosticUiBinding
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.PolicyEntryMode
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.productHomeCatalogs

@Composable
internal fun WfHome(
    healthState: WfHealthUiState,
    health: P2ReadSnapshot?,
    current: P2ReadSnapshot?,
    strict: P2ReadSnapshot?,
    strictReadOffered: Boolean,
    now: Instant,
    disconnected: Boolean,
    navigateTerminals: (WfHomeShortcut) -> Unit,
    terminalRow: @Composable (P2Row, P2ReadSnapshot) -> Unit,
    showDiagnostics: () -> Unit,
    openPage: (WfPage) -> Unit,
    available: Set<P2Capability>,
    busy: Boolean,
    history: @Composable () -> Unit,
) {
    val p = LocalWfV1Palette.current
    current?.rows?.firstNotNullOfOrNull { it.details.homeAlias }?.let { alias ->
        Text(wfIsolated(alias), Modifier.semantics { heading() }, style = MaterialTheme.typography.headlineMedium)
    }
    WfHomeHealth(healthState, showDiagnostics)
    current?.let { Text(stringResource(R.string.wf_v1_revision, it.revision), color = p.muted) }
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_metrics)
        if (disconnected) Text(stringResource(R.string.wf_health_no_live))
        else WfMetrics(current, health, now)
    }
    WfSectionTitle(R.string.wf_v1_protected)
    val terminalRows = wfV1TerminalHomeRows(strict, now)
    if (strict != null && terminalRows.isNotEmpty()) {
        WfContentCard {
            // Risk and unknown evidence stay ahead of green rows; no fake denominator.
            terminalRows.forEach { item -> terminalRow(item, strict) }
        }
    } else WfContentCard {
        val emptyTitle = when (wfV1ListEmpty(strict, disconnected, strictReadOffered)) {
            WfV1ListEmpty.UNAVAILABLE -> R.string.wf_v1_list_read_unavailable
            WfV1ListEmpty.VERIFIED_EMPTY -> R.string.wf_v1_no_objects
            else -> R.string.wf_v1_not_loaded
        }
        Text(stringResource(emptyTitle), color = p.muted)
    }
    WfAction(R.string.wf_v1_more_devices, primary = false,
        focusRequester = wfOriginFocus(WfPanel.ROOT, shortcut = WfHomeShortcut.TERMINALS)) {
        navigateTerminals(WfHomeShortcut.TERMINALS)
    }
    if (!disconnected && P2Capability.STRICT in available)
        WfAction(R.string.wf_workspace_review_exit, enabled = !busy, primary = false,
            focusRequester = wfOriginFocus(WfPanel.ROOT, shortcut = WfHomeShortcut.CHECK_EXIT, enabled = !busy)) {
            navigateTerminals(WfHomeShortcut.CHECK_EXIT)
        }
    if (!disconnected && P2Capability.SUBSCRIPTIONS in available)
        WfAction(R.string.wf_workspace_open_feeds, enabled = !busy, primary = false,
            focusRequester = wfOriginFocus(WfPanel.ROOT, shortcut = WfHomeShortcut.SUBSCRIPTIONS, enabled = !busy)) {
            openPage(WfPage.SUBSCRIPTIONS)
        }
    WfContentCard {
        history()
    }
}

@Composable
internal fun WfPolicySummary(packet: P2ReadSnapshot?, offered: Boolean, enabled: Boolean, read: () -> Unit) {
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_policy)
        val policy = packet?.rows?.singleOrNull()?.details?.policy
        when {
            !offered -> Text(stringResource(R.string.wf_v1_policy_unavailable))
            packet == null -> Text(stringResource(R.string.wf_v1_never))
            packet.rows.isEmpty() -> Text(stringResource(R.string.wf_v1_no_objects))
            policy == null -> Text(stringResource(R.string.wf_v1_policy_incomplete))
            else -> {
                Text(stringResource(R.string.wf_v1_policy_explain))
                WfFieldValue(R.string.wf_v1_last_sync, wfTime(packet.at))
                val on = stringResource(R.string.wf_v1_policy_on)
                val off = stringResource(R.string.wf_v1_policy_off)
                WfFieldValue(R.string.wf_v1_dns_hijack, if (policy.dnsHijack) on else off)
                WfFieldValue(R.string.wf_v1_fake_ip, if (policy.fakeIP) on else off)
                WfFieldValue(R.string.wf_v1_entry_mode, stringResource(when (policy.entryMode) {
                    PolicyEntryMode.WHITELIST -> R.string.wf_v1_whitelist
                    PolicyEntryMode.BLACKLIST -> R.string.wf_v1_blacklist
                }))
                WfFieldValue(R.string.wf_v1_enabled_rules, wfWholeNumber(policy.enabledRules))
                WfFieldValue(R.string.wf_v1_enabled_rewrites, wfWholeNumber(policy.enabledRewrites))
            }
        }
        if (offered) WfButton(R.string.wf_v1_read_policy, read, primary = false, enabled = enabled)
    }
}

@Composable
internal fun WfObjectDetail(
    row: P2Row, snapshot: P2ReadSnapshot, catalog: WfWorkspaceCatalog, departure: CredentialDeparture,
    objectActions: (@Composable (P2Row, P2ReadSnapshot) -> Unit)?,
    strictDetail: (@Composable (P2Row, P2ReadSnapshot) -> Unit)?,
    activeDiagnostic: ((P2Row) -> ActiveDiagnosticUiBinding?)?,
) {
    val capability = snapshot.action
    val now = catalog.now
    val live = catalog.live
    WfContentCard {
        Text(wfRowLabel(snapshot, row), Modifier.semantics { heading() }, style = MaterialTheme.typography.headlineMedium)
        val evidence = wfV1Evidence(row, snapshot.action, snapshot.at, now, live)
        WfEvidenceBadge(evidence, capability, row.id, announce = live)
        row.lastChecked?.let { Text(stringResource(R.string.wf_v1_seen_at, wfTime(it))) }
        when (capability) {
            P2Capability.STRICT -> WfTerminalEvidence(row, snapshot.at, now, live)
            P2Capability.SUBSCRIPTIONS -> WfFeedDetails(row)
            else -> Unit
        }
        if (capability == P2Capability.STRICT || capability == P2Capability.PROXIES)
            WfRouteDetails(row, snapshot, catalog.strict, now, live)
        if (!snapshot.productGrants.maintenance && !snapshot.productGrants.strictWrite &&
            snapshot.productGrants.actions.isEmpty()) Text(stringResource(R.string.wf_v1_safe_actions))
    }
    if (live) {
        CredentialDepartureScope(departure) { objectActions?.invoke(row, snapshot) }
        if (capability == P2Capability.STRICT) strictDetail?.invoke(row, snapshot)
        if (capability == P2Capability.PROXIES)
            activeDiagnostic?.invoke(row)?.let { WfV1ActiveDiagnostic(row.id, it) }
    }
}

@Composable
internal fun WfReadButtons(page: WfPage, busy: Boolean, disconnected: Boolean, message: String,
    read: (P2Capability) -> Unit, watching: Boolean, observe: (P2Capability) -> Unit, stop: () -> Unit,
    available: Set<P2Capability>, synchronizeHome: (() -> Unit)? = null) {
    val action = page.capability ?: return
    if (message.isNotBlank()) Text(message, color = LocalWfV1Palette.current.muted)
    if (synchronizeHome != null) {
        WfButton(R.string.wf_v1_sync_home, synchronizeHome, enabled = !busy && productHomeCatalogs.any { it in available })
    } else WfButton(R.string.wf_v1_synchronize, { read(action) }, enabled = !busy && action in available)
    if (watching) WfButton(R.string.wf_v1_stop_observe, stop, primary = false)
    else if (!disconnected && action in available && P2Capability.EVENTS in available) {
        WfButton(R.string.wf_v1_observe, { observe(action) }, primary = false, enabled = !busy)
    }
}

@Composable
internal fun WfFilters(filter: WfV1Filter, choose: (WfV1Filter) -> Unit, wideFont: Boolean) {
    val entries = listOf(
        WfV1Filter.ALL to R.string.wf_v1_all,
        WfV1Filter.VERIFIED to R.string.wf_v1_verified,
        WfV1Filter.ATTENTION to R.string.wf_v1_attention,
    )
    if (wideFont) {
        Column(Modifier.fillMaxWidth().selectableGroup(), verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            entries.forEach { (value, id) -> WfChoice(id, value == filter, { choose(value) }, Modifier.fillMaxWidth()) }
        }
    } else {
        Row(Modifier.fillMaxWidth().selectableGroup(), horizontalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            entries.forEach { (value, id) -> WfChoice(id, value == filter, { choose(value) }, Modifier.weight(1f)) }
        }
    }
}

@Composable
internal fun WfAppearance(mode: WfV1Appearance, choose: (WfV1Appearance) -> Unit) {
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_appearance)
        Column(Modifier.fillMaxWidth().selectableGroup(), verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            listOf(WfV1Appearance.SYSTEM to R.string.wf_v1_follow_system,
                WfV1Appearance.LIGHT to R.string.wf_v1_light, WfV1Appearance.DARK to R.string.wf_v1_dark)
                .forEach { (value, id) -> WfChoice(id, value == mode, { choose(value) }, Modifier.fillMaxWidth()) }
        }
        WfV1MotionSetting()
    }
}

@Composable
private fun WfChoice(@StringRes label: Int, selected: Boolean, choose: () -> Unit, modifier: Modifier) {
    WfRadioOption(stringResource(label), selected, modifier, centered = true, choose = choose)
}
