package org.wayfinder.remote.p0

import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfStrictChoices
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteSheet
import org.wayfinder.remote.p0.ui.v1.flow.WfMaintenanceState
import org.wayfinder.remote.p0.ui.v1.flow.WfV1MaintenanceSheet
import org.wayfinder.remote.p0.ui.v1.flow.WfV1TransactionBanner
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfRowLabel
import org.wayfinder.remote.p0.ui.v1.wfTime

@Composable
private fun StrictDisplay.trigger(from: StrictOrigin, allowed: Boolean = true) = key(operation, from) {
    rememberWfReviewTrigger(sheet != null && origin == from, allowed = canFocus && allowed,
        ready = !busy && (from != StrictOrigin.RECHECK || !watching))
}

@Composable
internal fun StrictDisplay.Detail(row: P2Row, packet: P2ReadSnapshot, events: StrictEvents) {
    val item = details[row.id]?.takeIf { it.packet === packet && it.row === row } ?: return
    if (pending) {
        Text(stringResource(R.string.wf_psw_review_pending))
        return
    }
    HorizontalDivider()
    WfSectionTitle(R.string.wf_workspace_check_heading)
    Text(stringResource(R.string.wf_workspace_check_help))
    WfAction(R.string.wf_workspace_approved, primary = false, busy = busy) {
        events.inspect(item, StrictInspectionIntent.Options)
    }
    item.options?.let { options ->
        WfStrictChoices(wfRowLabel(packet, row), options, busy, writable) { selected ->
            events.inspect(item, StrictInspectionIntent.Preview(selected))
        }
    }
    item.impact?.let { impact ->
        val trigger = rememberWfReviewTrigger(impactOpen, allowed = canFocus, ready = !busy)
        WfAction(R.string.wf_workspace_show_impact, primary = false, busy = busy, focusRequester = trigger) {
            events.inspect(item, StrictInspectionIntent.Impact(true))
        }
        if (impactOpen) WfV1MaintenanceSheet(
            WfMaintenanceState.ReadOnlyImpact(impact), busy, completionEpoch = 0L,
            close = { events.inspect(item, StrictInspectionIntent.Impact(false)) }, send = {},
        )
    }
    if (item.writable) {
        item.block?.let { Text(stringResource(it.message)) }
        if (item.plan) WfAction(R.string.wf_workspace_show_plan, enabled = item.block == null, busy = busy,
            primary = false, focusRequester = trigger(StrictOrigin.PLAN, allowed = item.block == null)) {
            events.inspect(item, StrictInspectionIntent.Plan)
        }
        if (item.receipt) WfAction(R.string.wf_workspace_show_receipt, busy = busy, primary = false,
            focusRequester = trigger(StrictOrigin.DETAIL)) { events.open(StrictOrigin.DETAIL) }
        if (message.isNotBlank()) Text(message)
    }
    if (item.note.isNotBlank()) Text(item.note)
}

@Composable
internal fun StrictDisplay.TrialNotice(events: StrictEvents) {
    if (!writable) return
    if (notice != null) {
        val label = when {
            deadline != null -> R.string.wf_transaction_open_strict
            notice == StrictTrialNotice.AWAITING -> StrictTrialNotice.UNKNOWN.label
            else -> notice.label
        }
        WfV1TransactionBanner(label, deadline, busy = busy, focusRequester = trigger(StrictOrigin.BANNER)) {
            events.open(StrictOrigin.BANNER)
        }
    } else if (recent) WfAction(
        if (cold == null) R.string.wf_host_trial_query_saved else R.string.wf_host_trial_query_again,
        primary = false, enabled = !watching && accessible, busy = busy, onClick = events.queryStored)
}

@Composable
internal fun StrictDisplay.WriteOverlay(events: StrictEvents, arm: () -> Unit) {
    sheet?.let { ProductStrictWriteSheet(it, busy = busy, close = events.close) { intent -> events.submit(intent, arm) } }
}

@Composable
internal fun StrictDisplay.SavedReceipt(events: StrictEvents) {
    if (!writable) return
    Text(stringResource(R.string.wf_host_strict_storage))
    if (operation != null) {
        WfAction(R.string.wf_workspace_last_receipt, primary = false, busy = busy,
            focusRequester = trigger(StrictOrigin.SETTINGS)) { events.open(StrictOrigin.SETTINGS) }
        if (recheck) WfAction(if (lookupOnly) R.string.wf_psw_query else R.string.wf_psw_recheck_original,
            enabled = !watching, primary = false, busy = busy,
            focusRequester = trigger(StrictOrigin.RECHECK), onClick = events.recheck)
    } else if (stored) {
        WfAction(R.string.wf_host_lookup_protected, enabled = accessible && !watching, busy = busy,
            primary = false, onClick = events.queryStored)
        if (!accessible) Text(stringResource(R.string.wf_host_unlock_for_lookup))
    }
    cold?.let { receipt ->
        val phase = when (receipt.phase) {
            "preview" -> R.string.wf_host_phase_preview
            "confirmed" -> R.string.wf_host_phase_confirmed
            "rolledBack" -> R.string.wf_host_phase_rolled_back
            "needsLocal" -> R.string.wf_host_phase_needs_local
            "expired" -> R.string.wf_host_phase_expired
            "conflict" -> R.string.wf_host_phase_conflict
            else -> R.string.wf_host_phase_unknown
        }
        Text(stringResource(R.string.wf_change_operation, wfIsolated(receipt.operationId)))
        Text(stringResource(R.string.wf_health_cold_state, stringResource(phase), wfTime(receipt.at)))
    }
    if (message.isNotBlank()) Text(message)
}
