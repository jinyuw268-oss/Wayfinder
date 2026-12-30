package org.wayfinder.remote.p0.ui.v1.flow

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.P3Kind
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.ui.v1.LocalWfV1Motion
import org.wayfinder.remote.p0.ui.v1.LocalWfV1Palette
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfPairCode
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.WfV1Size
import org.wayfinder.remote.p0.ui.v1.WfV1Space
import org.wayfinder.remote.p0.ui.v1.WfV1WaitNotice
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.rememberWfV1SelectionFeedback
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.wfReviewNeedsPage
import org.wayfinder.remote.p0.ui.v1.wfV1MaintenanceTitle
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

/** Only recomposes at the server-issued deadline, not once per second or after expiry. */
@Composable
private fun flowNow(deadline: Instant?): Instant {
    var now by remember(deadline) { mutableStateOf(Instant.now()) }
    LaunchedEffect(deadline) {
        if (deadline != null && deadline.isAfter(now)) {
            delay(Duration.between(now, deadline).toMillis().coerceAtLeast(1) + 1)
            now = maxOf(Instant.now(), deadline)
        }
    }
    return now
}

@Composable
internal fun WfV1PairFlow(state: WfPairState, busy: Boolean, close: () -> Unit, send: (WfPairIntent) -> Unit) {
    var reviewed by remember(state) { mutableStateOf(false) }
    val expires = when (state) {
        is WfPairState.ReviewIdentity -> state.expiresAt
        is WfPairState.Waiting -> state.expiresAt
        else -> null
    }
    val now = flowNow(expires)
    val expired = expires?.isAfter(now) == false
    val actions = wfPairActions(state, now, reviewed)
    fun dispatch(action: WfPairIntent) {
        if (!busy && action in wfPairActions(state, Instant.now(), reviewed)) send(action)
    }
    val title = when {
        expired -> R.string.wf_v1f_expired
        state == WfPairState.Scan -> R.string.wf_v1f_scan_title
        state is WfPairState.ReviewIdentity -> R.string.wf_v1f_identity_title
        state is WfPairState.Waiting -> R.string.wf_v1f_wait_title
        else -> R.string.wf_v1f_pair_error
    }
    WfReviewSheet(title, close, fullPage = true, immediate = true, busy = busy, actions = {
        when (state) {
            is WfPairState.ReviewIdentity -> {
                if (!expired) WfAction(R.string.wf_v1f_continue_login,
                    WfPairIntent.CONFIRM_IDENTITY in actions, busy = busy,
                    disabledReason = stringResource(R.string.wf_review_match_first)) {
                    dispatch(WfPairIntent.CONFIRM_IDENTITY)
                }
                WfAction(R.string.wf_v1f_discard, !busy, primary = false) { dispatch(WfPairIntent.DISCARD_SCAN) }
            }
            else -> Unit
        }
        if (WfPairIntent.BEGIN_SCAN in actions) WfAction(R.string.wf_v1f_begin_scan, !busy) { dispatch(WfPairIntent.BEGIN_SCAN) }
        if (WfPairIntent.CAMERA_SETTINGS in actions) WfAction(R.string.wf_v1f_camera_settings, !busy) {
            dispatch(WfPairIntent.CAMERA_SETTINGS)
        }
        if (WfPairIntent.CHECK_APPROVAL in actions) WfAction(R.string.wf_v1f_check_approval, !busy) {
            dispatch(WfPairIntent.CHECK_APPROVAL)
        }
        if (WfPairIntent.RETURN_TO_WELCOME in actions) WfAction(R.string.wf_v1f_back, !busy, primary = false) {
            dispatch(WfPairIntent.RETURN_TO_WELCOME)
        }
    }) {
        when {
            expired -> {
                FlowNotice(R.string.wf_v1f_expired_explain)
            }
            state == WfPairState.Scan -> {
                Text(stringResource(R.string.wf_v1f_scan_help))
            }
            state is WfPairState.ReviewIdentity -> {
                Text(stringResource(R.string.wf_v1f_identity_help))
                WfFieldValue(R.string.wf_v1f_origin, wfIsolated(state.origin))
                WfFieldValue(R.string.wf_v1f_issuer, wfIsolated(state.issuer))
                WfFieldValue(R.string.wf_v1f_router, wfIsolated(state.router))
                WfFieldValue(R.string.wf_v1f_fingerprint, state.fingerprint.chunked(8).joinToString(" "),
                    mono = true)
                WfFieldValue(R.string.wf_v1f_expiry_label, serverTime(state.expiresAt))
                WfV1Remaining(state.expiresAt)
                FlowCheck(reviewed, { reviewed = it }, !busy, R.string.wf_v1f_identity_match)
            }
            state is WfPairState.Waiting -> {
                Text(stringResource(R.string.wf_v1f_wait_help))
                WfFieldValue(R.string.wf_v1f_phone_alias, wfIsolated(state.alias))
                WfPhoneFingerprint(R.string.wf_v1f_device, state.device)
                Text(stringResource(R.string.wf_v1f_code), style = MaterialTheme.typography.labelLarge)
                WfPairCode(state.code)
                WfFieldValue(R.string.wf_v1f_expiry_label, serverTime(state.expiresAt))
                WfV1Remaining(state.expiresAt)
                WfFieldValue(R.string.wf_v1f_requested_scope, state.requestedScope.joinToString(
                    stringResource(R.string.wf_review_scope_join), transform = ::wfIsolated))
            }
            state is WfPairState.Fault -> {
                FlowNotice(when (state) {
                    WfPairState.Fault.CAMERA_PERMISSION -> R.string.wf_v1f_camera_denied
                    WfPairState.Fault.CAMERA_SETTINGS -> R.string.wf_v1f_camera_settings_help
                    WfPairState.Fault.CAMERA_CANCELED -> R.string.wf_v1f_camera_canceled
                    WfPairState.Fault.EXPIRED -> R.string.wf_v1f_expired_explain
                    WfPairState.Fault.PIN_MISMATCH -> R.string.wf_v1f_pin_bad
                    WfPairState.Fault.CANCELED -> R.string.wf_v1f_canceled
                    WfPairState.Fault.ROUTER_REFUSED -> R.string.wf_v1f_refused
                })
            }
        }
    }
}

/** Non-authorized presentation only. There is no bundled data or navigation into old objects. */
@Composable
internal fun WfV1AccessRestriction(state: WfAccessRestriction, busy: Boolean, send: (WfRestrictionIntent) -> Unit) {
    val (title, explanation) = when (state) {
        WfAccessRestriction.LOCKED -> R.string.wf_v1f_locked to R.string.wf_v1f_locked_help
        WfAccessRestriction.FROZEN -> R.string.wf_v1f_frozen to R.string.wf_v1f_frozen_help
        WfAccessRestriction.REVOKED -> R.string.wf_v1f_revoked to R.string.wf_v1f_revoked_help
        WfAccessRestriction.SESSION_EXPIRED -> R.string.wf_v1f_session_expired to R.string.wf_v1f_session_help
        WfAccessRestriction.UNVERIFIED -> R.string.wf_v1f_unverified to R.string.wf_v1f_unverified_help
    }
    WfContentCard {
        WfSectionTitle(title)
        FlowNotice(explanation)
        WfV1WaitNotice(busy, title.toLong(), stringResource(title))
        wfRestrictionActions(state).forEach { action ->
            val text = when (action) {
                WfRestrictionIntent.OPEN_BROWSER -> R.string.wf_v1f_continue_login
                WfRestrictionIntent.UNLOCK -> R.string.wf_v1f_unlock
                WfRestrictionIntent.RECHECK -> R.string.wf_v1f_recheck
                WfRestrictionIntent.RETURN_TO_PAIRING -> R.string.wf_v1f_back
            }
            WfAction(text, !busy) { if (!busy) send(action) }
        }
    }
}

@Composable
internal fun WfV1StrictPreviewChoices(
    targetLabel: String, options: List<WfApprovedExitChoice>, busy: Boolean, preview: (WfApprovedExitChoice) -> Unit,
) {
    WfContentCard {
        WfSectionTitle(R.string.wf_v1f_approved_exits)
        WfFieldValue(R.string.wf_v1f_target, wfIsolated(targetLabel))
        if (options.isEmpty()) {
            FlowNotice(R.string.wf_v1f_no_options)
        } else {
            Text(stringResource(R.string.wf_v1f_inspect_help))
            options.distinctBy { it.id }.forEach { entry ->
                WfAction(stringResource(R.string.wf_v1f_preview_choice, wfIsolated(entry.label)),
                    primary = false, busy = busy) { preview(entry) }
            }
        }
    }
}

@Composable
internal fun WfV1MaintenanceFlow(
    state: WfMaintenanceState, busy: Boolean, completionEpoch: Long, close: () -> Unit, send: (WfMaintenanceIntent) -> Unit,
) {
    val deadline = when (state) {
        is WfMaintenanceState.SignedPreview -> state.plan.expires
        is WfMaintenanceState.Operation -> state.receipt?.takeIf { it.id == state.reference.id }?.confirmBy
        else -> null
    }
    val now = flowNow(deadline)
    val reviewIdentity = (state as? WfMaintenanceState.SignedPreview)?.plan?.ref
    var reviewed by remember(reviewIdentity, completionEpoch) { mutableStateOf(false) }
    var sent by remember(state, completionEpoch) { mutableStateOf(false) }
    var decision by remember(state, completionEpoch) { mutableStateOf<WfMaintenanceAction?>(null) }
    val actions = wfMaintenanceActions(state, now, reviewed, busy || sent)
    fun dispatch(action: WfMaintenanceAction) {
        if (action !in wfMaintenanceActions(state, Instant.now(), reviewed, busy || sent)) return
        val intent = when (action) {
            WfMaintenanceAction.VERIFY_APPLY -> (state as? WfMaintenanceState.SignedPreview)?.let {
                WfMaintenanceIntent.VerifyAndApply(it.plan)
            }
            WfMaintenanceAction.QUERY -> (state as? WfMaintenanceState.Operation)?.let {
                WfMaintenanceIntent.CheckReceipt(it.reference)
            }
            WfMaintenanceAction.KEEP -> (state as? WfMaintenanceState.Operation)?.let {
                WfMaintenanceIntent.KeepTrial(it.reference)
            }
            WfMaintenanceAction.ROLLBACK -> (state as? WfMaintenanceState.Operation)?.let {
                WfMaintenanceIntent.RollbackTrial(it.reference)
            }
        } ?: return
        sent = true
        send(intent)
    }
    val title = when (state) {
        is WfMaintenanceState.NotAvailable -> R.string.wf_v1f_write_disabled
        is WfMaintenanceState.ReadOnlyImpact -> R.string.wf_v1f_impact_only
        is WfMaintenanceState.SignedPreview -> R.string.wf_v1f_signed_preview
        is WfMaintenanceState.Operation -> {
            val receipt = state.receipt?.takeIf { !state.interrupted && it.id == state.reference.id }
            val confirmBy = receipt?.confirmBy
            when (receipt?.phase) {
                "awaitingConfirmation" -> if (confirmBy?.isAfter(now) == true) R.string.wf_v1f_trial else R.string.wf_v1f_pending
                "confirmed" -> R.string.wf_v1f_saved
                "rolledBack" -> R.string.wf_v1f_rolled_back
                "needsLocal" -> R.string.wf_v1f_needs_local_title
                "expired" -> R.string.wf_v1f_transaction_expired
                "conflict" -> R.string.wf_v1f_conflict
                "preparing", "committing", "rollingBack" -> R.string.wf_v1f_working
                else -> R.string.wf_v1f_pending
            }
        }
    }
    val captions = (state as? WfMaintenanceState.ReadOnlyImpact)?.impact?.let {
        wfStrictCaptions(it.targetLabel, it.before, it.after, it.ordinals)
    }
    val longReview = when (state) {
        is WfMaintenanceState.SignedPreview -> state.plan.rows.size > 1 || state.plan.rows.any {
            wfReviewNeedsPage(1, it.id, it.old, it.next)
        }
        is WfMaintenanceState.ReadOnlyImpact -> with(requireNotNull(captions)) {
            wfReviewNeedsPage(1, target, before, after)
        }
        else -> false
    }
    val immediate = when (state) {
        is WfMaintenanceState.NotAvailable -> true
        is WfMaintenanceState.ReadOnlyImpact -> false
        is WfMaintenanceState.SignedPreview ->
            state.plan.kind == P3Kind.REPLACE_CREDENTIAL || !state.plan.expires.isAfter(now)
        is WfMaintenanceState.Operation -> state.interrupted || !state.transportReady ||
            deadline?.isAfter(now) == false || state.receipt?.phase in setOf("needsLocal", "conflict", "expired")
    }
    WfReviewSheet(title, close, fullPage = longReview, immediate = immediate, busy = busy || sent, actions = {
        when (state) {
            is WfMaintenanceState.SignedPreview -> {
                if (state.plan.expires.isAfter(now)) {
                    WfAction(R.string.wf_v1f_verify_apply, WfMaintenanceAction.VERIFY_APPLY in actions,
                        busy = busy || sent, disabledReason = stringResource(R.string.wf_review_read_first)) {
                        dispatch(WfMaintenanceAction.VERIFY_APPLY)
                    }
                }
            }
            is WfMaintenanceState.Operation -> {
                WfAction(R.string.wf_v1f_query_receipt, WfMaintenanceAction.QUERY in actions,
                    primary = false) { dispatch(WfMaintenanceAction.QUERY) }
                if (WfMaintenanceAction.KEEP in actions) {
                    val trigger = rememberWfReviewTrigger(decision == WfMaintenanceAction.KEEP)
                    WfAction(R.string.wf_v1f_review_keep, focusRequester = trigger) {
                        decision = WfMaintenanceAction.KEEP
                    }
                }
                if (WfMaintenanceAction.ROLLBACK in actions) {
                    val trigger = rememberWfReviewTrigger(decision == WfMaintenanceAction.ROLLBACK)
                    WfAction(R.string.wf_v1f_review_rollback, primary = false, focusRequester = trigger) {
                        decision = WfMaintenanceAction.ROLLBACK
                    }
                }
            }
            else -> Unit
        }
        WfAction(R.string.wf_v1_back, primary = false, onClick = wfReviewDismiss(close))
    }) {
        when (state) {
            is WfMaintenanceState.NotAvailable -> {
                FlowNotice(when (state) {
                    WfMaintenanceState.NotAvailable.MISSING_CAPABILITY -> R.string.wf_v1f_missing_cap
                    WfMaintenanceState.NotAvailable.READ_ONLY_ROLE -> R.string.wf_v1f_read_role
                    WfMaintenanceState.NotAvailable.OFFLINE -> R.string.wf_v1f_offline
                    WfMaintenanceState.NotAvailable.NEEDS_LOCAL -> R.string.wf_v1f_needs_local
                })
            }
            is WfMaintenanceState.ReadOnlyImpact -> {
                val x = state.impact
                FlowNotice(R.string.wf_v1f_impact_only_help)
                val names = requireNotNull(captions)
                WfFieldValue(R.string.wf_v1f_target, names.target)
                WfFieldValue(R.string.wf_v1f_before, names.before)
                WfFieldValue(R.string.wf_v1f_after, names.after)
                WfFieldValue(R.string.wf_v1f_revision, wfWholeNumber(x.revision))
                WfFieldValue(R.string.wf_v1f_hops, wfWholeNumber(x.requiredHops))
            }
            is WfMaintenanceState.SignedPreview -> {
                val plan = state.plan
                Text(stringResource(wfV1MaintenanceTitle(plan.kind)))
                WfFieldValue(R.string.wf_v1f_expiry_label, serverTime(plan.expires))
                WfV1Remaining(plan.expires)
                plan.rows.forEach { row ->
                    HorizontalDivider(color = LocalWfV1Palette.current.line)
                    WfFieldValue(R.string.wf_v1f_target, wfIsolated(row.id))
                    WfFieldValue(R.string.wf_v1f_revision, wfWholeNumber(row.revision))
                    WfFieldValue(R.string.wf_v1f_before, wfIsolated(row.old))
                    WfFieldValue(R.string.wf_v1f_after, wfIsolated(row.next))
                    if (row.guarded) WfFieldValue(R.string.wf_v1f_hops, wfWholeNumber(row.hops))
                }
                FlowNotice(R.string.wf_v1f_trial_risk)
                if (plan.expires.isAfter(now)) {
                    FlowCheck(reviewed, { reviewed = it }, !busy && !sent, R.string.wf_v1f_review_all)
                } else FlowNotice(R.string.wf_v1f_plan_expired)
            }
            is WfMaintenanceState.Operation -> {
                val receipt = state.receipt?.takeIf { !state.interrupted && it.id == state.reference.id }
                val confirmBy = receipt?.confirmBy
                WfFieldValue(R.string.wf_v1f_operation, wfIsolated(state.reference.id))
                receipt?.let { WfFieldValue(R.string.wf_v1f_receipt_at, serverTime(it.serverAt)) }
                if (receipt?.phase == "awaitingConfirmation") WfV1Remaining(confirmBy)
                if (confirmBy != null && receipt.phase == "awaitingConfirmation" && confirmBy.isAfter(now)) {
                    WfFieldValue(R.string.wf_v1f_deadline, serverTime(confirmBy))
                    FlowNotice(R.string.wf_v1f_trial_uncommitted)
                }
                if (!state.transportReady || receipt == null || confirmBy?.isAfter(now) == false && receipt.phase == "awaitingConfirmation") {
                    FlowNotice(R.string.wf_v1f_pending_help)
                }
            }
        }
    }
    decision?.takeIf { it in actions }?.let { action ->
        val keep = action == WfMaintenanceAction.KEEP
        AlertDialog(
            properties = androidx.compose.ui.window.DialogProperties(securePolicy = androidx.compose.ui.window.SecureFlagPolicy.SecureOn),
            onDismissRequest = { decision = null },
            title = { WfSectionTitle(if (keep) R.string.wf_v1f_review_keep else R.string.wf_v1f_review_rollback) },
            text = { Text(stringResource(if (keep) R.string.wf_v1f_keep_help else R.string.wf_v1f_rollback_help)) },
            confirmButton = {
                WfAction(if (keep) R.string.wf_v1f_keep_now else R.string.wf_v1f_rollback_now, danger = !keep) {
                    decision = null
                    dispatch(action)
                }
            },
            dismissButton = {
                WfAction(R.string.wf_v1f_cancel, primary = false) { decision = null }
            },
        )
    }
}

@Composable
private fun FlowNotice(@StringRes text: Int) =
    Text(stringResource(text), Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        color = LocalWfV1Palette.current.sub)

@Composable
internal fun WfPhoneFingerprint(@StringRes title: Int, device: String) {
    val label = stringResource(title)
    val spoken = wfFingerprintText(device, spoken = true)
    val description = stringResource(R.string.wf_review_spoken_id, label, spoken)
    Column(Modifier.fillMaxWidth().clearAndSetSemantics { contentDescription = description }) {
        Text(label, style = MaterialTheme.typography.labelLarge)
        Text(wfFingerprintText(device, spoken = false), fontFamily = FontFamily.Monospace)
    }
}

@Composable
private fun FlowCheck(checked: Boolean, onChange: (Boolean) -> Unit, enabled: Boolean, @StringRes description: Int) {
    val changed = rememberWfV1SelectionFeedback()
    Row(Modifier.fillMaxWidth().heightIn(min = WfV1Size.minTap)
        .toggleable(checked, enabled = enabled, role = Role.Checkbox) { value ->
            if (enabled && value != checked) {
                onChange(value)
                changed(true)
            }
        },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
        key(if (LocalWfV1Motion.current.reduced) checked else null) {
            Checkbox(checked, onCheckedChange = null, enabled = enabled)
        }
        Text(stringResource(description))
    }
}

private fun serverTime(time: Instant): String =
    DateTimeFormatter.ISO_OFFSET_DATE_TIME.withZone(ZoneId.systemDefault()).format(time)
