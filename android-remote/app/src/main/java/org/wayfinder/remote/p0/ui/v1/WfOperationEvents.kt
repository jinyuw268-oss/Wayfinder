package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import java.time.LocalDate
import java.time.ZoneId
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.ProductEvent
import org.wayfinder.remote.p0.R

internal const val WF_HISTORY_LIMIT = 256

@StringRes
internal fun wfEventAction(action: String): Int = when (action) {
    "strict.pause" -> R.string.wf_record_action_pause
    "strict.resume" -> R.string.wf_record_action_resume
    "strict.check" -> R.string.wf_record_action_check
    "strict.changeExit" -> R.string.wf_record_action_change_exit
    "proxy.select" -> R.string.wf_record_action_select
    "subscription.refresh" -> R.string.wf_record_action_refresh
    "chain.update" -> R.string.wf_record_action_update
    "chain.test" -> R.string.wf_record_action_test
    "chain.edit" -> R.string.wf_record_action_edit
    "exit.replaceSecret" -> R.string.wf_record_action_secret
    "device.revoke", "device-revoke" -> R.string.wf_record_action_revoke
    "device.invite", "device-invite" -> R.string.wf_record_action_invite
    "device.confirmInvite", "device-confirm-invite" -> R.string.wf_record_action_approve_invite
    "pairBegin", "pair-begin" -> R.string.wf_record_action_pair
    "pairProof", "pair-proof" -> R.string.wf_record_action_proof
    "pairConfirm", "pair-confirm" -> R.string.wf_record_action_confirm
    "recovery-denied" -> R.string.wf_record_action_recovery_denied
    "emergency-redeem" -> R.string.wf_record_action_redeem
    "replace-self", "replace-lost-local" -> R.string.wf_record_action_replace
    "lab-maintenance-withdrawn" -> R.string.wf_record_action_withdraw
    "maintenance-outcome" -> R.string.wf_record_action_outcome
    "lab-maintenance-scope" -> R.string.wf_record_action_grant_maintenance
    "lab-authorization-scope" -> R.string.wf_record_action_grant_admin
    "product-diagnostic-scope" -> R.string.wf_record_action_grant_diagnostic
    "replace-self-local-grant" -> R.string.wf_record_action_grant_replacement
    "recovery-rotate" -> R.string.wf_record_action_rotate
    "recovery-successor-reissue" -> R.string.wf_record_action_reissue
    "recovery-successor-confirm" -> R.string.wf_record_action_approve_successor
    else -> R.string.wf_record_action_unknown
}

internal enum class WfRecordResult(@get:StringRes val label: Int, @get:StringRes val next: Int) {
    PREVIEW(R.string.wf_record_result_preview, R.string.wf_record_next_preview),
    PREPARING(R.string.wf_record_result_preparing, R.string.wf_record_next_query),
    TRIAL(R.string.wf_record_result_trial, R.string.wf_record_next_trial),
    COMMITTING(R.string.wf_record_result_committing, R.string.wf_record_next_query),
    ROLLING_BACK(R.string.wf_record_result_rolling_back, R.string.wf_record_next_query),
    EXPIRED(R.string.wf_record_result_expired, R.string.wf_record_next_sync),
    CONFIRMED(R.string.wf_record_result_confirmed, R.string.wf_record_next_sync),
    REVERTED(R.string.wf_record_result_reverted, R.string.wf_record_next_reverted),
    DENIED(R.string.wf_record_result_denied, R.string.wf_record_next_permission),
    LOCAL(R.string.wf_record_result_local, R.string.wf_record_next_local),
    CONFLICT(R.string.wf_record_result_conflict, R.string.wf_record_next_sync),
    UNKNOWN(R.string.wf_record_result_unknown, R.string.wf_record_next_query),
}

internal fun wfRecordResult(result: String?): WfRecordResult = when (result) {
    "preview" -> WfRecordResult.PREVIEW
    "preparing" -> WfRecordResult.PREPARING
    "awaitingConfirmation" -> WfRecordResult.TRIAL
    "committing" -> WfRecordResult.COMMITTING
    "rollingBack" -> WfRecordResult.ROLLING_BACK
    "expired" -> WfRecordResult.EXPIRED
    "confirmed", "ok" -> WfRecordResult.CONFIRMED
    "rolledBack" -> WfRecordResult.REVERTED
    "denied", "forbidden" -> WfRecordResult.DENIED
    "needsLocal" -> WfRecordResult.LOCAL
    "conflict" -> WfRecordResult.CONFLICT
    else -> WfRecordResult.UNKNOWN
}

/** A configuration revision is a different counter from an audit revision.
 * Keep only the latter in navigation, and never cache a record across snapshots. */
internal fun wfOperationEvents(snapshot: P2ReadSnapshot?): List<ProductEvent>? {
    val current = wfAccountOverview(snapshot) ?: return null
    val events = current.details.events ?: return null
    if (events.size > WF_HISTORY_LIMIT || events.any { it.revision <= 0 || it.at.isAfter(current.at) } ||
        events.map { it.revision }.toSet().size != events.size) return null
    return events.sortedWith(compareByDescending<ProductEvent> { it.at }.thenByDescending { it.revision })
}

internal fun wfRecordByRevision(snapshot: P2ReadSnapshot?, revision: Long): ProductEvent? =
    wfOperationEvents(snapshot)?.singleOrNull { it.revision == revision }

internal fun wfRecordDays(events: List<ProductEvent>, zone: ZoneId): Map<LocalDate, List<ProductEvent>> =
    events.groupBy { it.at.atZone(zone).toLocalDate() }

internal fun wfEarlierCursor(snapshot: P2ReadSnapshot?, events: List<ProductEvent>): Long? =
    wfAccountOverview(snapshot)?.details?.nextBefore?.takeIf { before ->
        events.size < WF_HISTORY_LIMIT && before > 0 && before == events.minOfOrNull { it.revision }
    }
