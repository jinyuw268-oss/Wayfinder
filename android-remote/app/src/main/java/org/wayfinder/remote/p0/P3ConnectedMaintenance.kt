package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfReviewStatus
import org.wayfinder.remote.p0.ui.v1.WfChainReview
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFeedReviewSummary
import org.wayfinder.remote.p0.ui.v1.WfPausedReview
import org.wayfinder.remote.p0.ui.v1.WfPlanRow
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfStagedReference
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.WfV1Space
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfPlanTitle
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.wfReviewTime
import org.wayfinder.remote.p0.ui.v1.wfTime
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

internal data class P3ConnectedState(
    val plan: P3Plan? = null,
    val ref: P3Reference? = null,
    val outcome: P3Outcome? = null,
    val awaiting: Boolean = false,
    val label: String = "",
    val trial: ProductTrialRead? = null,
    val chain: ProductChainReview? = null,
) {
    fun interrupted() = if (ref == null) P3ConnectedState() else P3ConnectedState(ref = ref, awaiting = true)
}

@Composable
private fun MaintenanceOutcome(outcome: P3Outcome, keepPaused: Boolean = false) {
    val phase = when (outcome.phase) {
        "preview" -> R.string.wf_change_preview
        "preparing" -> R.string.wf_change_preparing
        "awaitingConfirmation" -> if (keepPaused) R.string.wf_change_check_paused else R.string.wf_change_pending
        "committing" -> R.string.wf_change_committing
        "confirmed" -> R.string.wf_change_confirmed
        "rollingBack" -> R.string.wf_change_rolling_back
        "rolledBack" -> R.string.wf_change_rolled_back
        "expired" -> R.string.wf_change_expired
        "conflict" -> R.string.wf_change_conflict
        else -> R.string.wf_change_local
    }
    WfReviewStatus(
        stringResource(R.string.wf_change_record, stringResource(phase), wfTime(outcome.serverAt)),
        alert = phase == R.string.wf_change_local || phase == R.string.wf_change_conflict,
    )
}

/** A saved result never supplies a plan, signing callback or trial decision. */
@Composable
internal fun StoredMaintenanceReceipt(
    outcome: P3Outcome?, failed: Boolean, unlocked: Boolean,
    busy: Boolean, query: () -> Unit, dismiss: () -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }
    val trigger = rememberWfReviewTrigger(expanded)
    WfAction(R.string.wf_health_stored_receipt, primary = false, focusRequester = trigger) { expanded = true }
    if (!expanded) return
    val close = { expanded = false }
    val terminal = coldReceiptIsTerminal(outcome?.phase)
    WfReviewSheet(R.string.wf_health_stored_receipt, close, busy = busy, immediate = !unlocked,
        actions = {
            if (terminal) {
                WfAction(R.string.wf_change_close_sync, primary = false, busy = busy, onClick = dismiss)
            } else {
                WfAction(R.string.wf_change_stored_query, primary = false, enabled = unlocked, busy = busy,
                    onClick = query)
            }
            WfAction(R.string.wf_health_collapse, primary = false, onClick = wfReviewDismiss(close))
        },
    ) {
        if (outcome != null) {
            Text(stringResource(R.string.wf_change_operation, wfIsolated(outcome.id)))
            MaintenanceOutcome(outcome)
            outcome.confirmationDeadline()?.let { Text(stringResource(R.string.wf_change_deadline, wfTime(it))) }
        }
        if (!terminal) {
            Text(stringResource(R.string.wf_change_stored_readonly))
            if (failed) Text(stringResource(R.string.wf_change_stored_failed))
            if (!unlocked) Text(stringResource(R.string.wf_change_stored_locked))
        }
    }
}

@Composable
internal fun P3ConnectedMaintenance(
    state: P3ConnectedState, busy: Boolean, run: (P3Request) -> Unit,
    isFeed: Boolean = false, feed: StagedFeedRefresh? = null, sourceAlias: String? = null,
    keepPaused: Boolean = false, pausedCheck: ProductPausedCheck? = null,
    name: (String) -> String? = { null }, replacingCredential: Boolean = false,
    inPlaceChain: Boolean = false, chain: ProductChainReview? = null,
    canDecide: Boolean = true, blockReason: ProductActionBlock? = null,
    stagedCredential: StagedCredential? = null, reviewedKind: P3Kind? = null,
    namesVerified: Boolean = false,
    modalClose: (() -> Unit)? = null, dismiss: (() -> Unit)? = null,
) {
    val review = MaintenanceReview(state, reviewedKind, canDecide, blockReason, isFeed, feed, sourceAlias,
        replacingCredential, stagedCredential, keepPaused, pausedCheck, inPlaceChain, chain, namesVerified)
    val active = review.plan != null || review.pending
    val now = wfReviewTime(
        review.plan?.expires, review.trialDeadline,
        review.checked?.guardedAt?.plusSeconds(PRODUCT_OBSERVATION_SECONDS)?.plusMillis(1),
        feed?.observedAt?.takeIf { active && isFeed }?.plusSeconds(120),
        stagedCredential?.expiresAt?.takeIf { review.plan != null && replacingCredential },
    )
    var reviewed by remember(review.plan?.ref, feed, sourceAlias, pausedCheck, chain, canDecide, blockReason, namesVerified) {
        mutableStateOf(false)
    }
    val content: @Composable () -> Unit = {
        WfMaintenanceSummary(review, now, reviewed) { id ->
            maintenanceName(id, feed, name)
        }
    }
    val buttons: @Composable () -> Unit = {
        WfMaintenanceActions(review, now, reviewed, { reviewed = it }, busy, run, dismiss)
    }
    if (modalClose != null) {
        val full = review.fullReviewPage(name)
        WfReviewSheet(R.string.wf_plan_review, modalClose, fullPage = full,
            busy = busy, immediate = replacingCredential || state.awaiting,
            step = when {
                review.pending -> 2
                review.settled -> 3
                reviewed -> 1
                else -> 0
            },
            actions = {
                buttons()
                WfAction(R.string.wf_health_collapse, primary = false, onClick = wfReviewDismiss(modalClose))
            },
        ) { content() }
    } else {
        Column(verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
            WfContentCard {
                WfSectionTitle(R.string.wf_plan_product)
                content()
            }
            buttons()
        }
    }
}

@Composable
private fun WfMaintenanceSummary(
    review: MaintenanceReview, now: Instant, reviewed: Boolean, name: (String) -> String?,
) {
    val state = review.state
    val plan = review.plan
    Text(stringResource(R.string.wf_plan_scope))
    Text(state.label.ifBlank { stringResource(if (state.awaiting) R.string.wf_plan_lost else R.string.wf_plan_default_status) })
    review.block?.let { WfReviewStatus(stringResource(it.message), alert = true) }
    if (!review.canDecide && (plan != null || review.pending)) Text(stringResource(R.string.wf_plan_readonly))
    if (plan != null || review.pending) {
        if (!review.namesVerified) Text(stringResource(R.string.wf_plan_missing_names))
        if (review.inPlaceChain) WfChainReview(review.chain, review.pending, name)
        if (review.keepPaused) WfPausedReview(review.paused)
        if (review.isFeed) {
            val feed = review.feed
            if (feed != null && review.feedValid(now)) {
                Text(stringResource(R.string.wf_stage_feed_source, wfIsolated(review.source.orEmpty())))
                if (plan != null && feed.replacesCredential) WfStagedReference(feed.reference, feed.credentialExpiresAt, now)
                WfFeedReviewSummary(feed)
            } else Text(stringResource(R.string.wf_plan_feed_expired))
        }
        if (review.replacing) Text(stringResource(R.string.wf_plan_groups))
    }
    if (plan != null) {
        if (!review.keepPaused && !review.inPlaceChain) WfSectionTitle(wfPlanTitle(plan.kind))
        Text(stringResource(R.string.wf_plan_until, wfTime(plan.expires)))
        if (!now.isBefore(plan.expires)) Text(stringResource(R.string.wf_plan_expired))
        if (!review.credentialValid(now)) Text(stringResource(R.string.wf_stage_expired_plan))
        if (!review.inPlaceChain) {
            val names = maintenancePlanLabels(plan.rows, plan.kind, name)
            plan.rows.forEach { row -> WfPlanRow(row, plan.kind, names) }
        }
        if (reviewed) {
            Text(stringResource(R.string.wf_change_store_notice))
            if (!review.keepPaused) {
                Text(stringResource(R.string.wf_plan_after_sign))
                if (plan.kind in strictControlActions) Text(stringResource(R.string.wf_plan_guard_note))
            }
        }
    }
    review.reference?.let { Text(stringResource(R.string.wf_change_operation, wfIsolated(it.id))) }
    review.result?.let { MaintenanceOutcome(it, review.keepPaused) }
    if (review.canQuery && review.result == null) Text(stringResource(R.string.wf_plan_lost_reply))
    review.trialDeadline?.let { deadline ->
        Text(stringResource(R.string.wf_change_deadline, wfTime(deadline)))
        val checked = review.checked
        if (!review.guardCurrent(now) && checked != null && review.block == null) {
            WfReviewStatus(stringResource(R.string.wf_health_wait_guards), alert = true)
        }
        if (checked == null) WfReviewStatus(stringResource(R.string.wf_plan_unchecked), alert = true)
        else {
            Text(stringResource(R.string.wf_plan_checked, wfIsolated(checked.alias),
                wfWholeNumber(checked.revision), wfTime(checked.at)))
            Text(stringResource(when {
                !review.keepPaused -> R.string.wf_plan_limited
                review.pauseConfirmed -> R.string.wf_plan_kept_paused
                else -> R.string.wf_plan_invalid_pause
            }))
            if (review.isFeed && !review.feedConfirmed(now)) Text(stringResource(R.string.wf_plan_invalid_source))
        }
        WfV1Remaining(deadline, now = now, secondsText = R.string.wf_psw_trial_time)
    }
    if (review.settled) Text(stringResource(R.string.wf_plan_sync))
}

@Composable
private fun WfMaintenanceActions(
    review: MaintenanceReview, now: Instant, reviewed: Boolean, setReview: (Boolean) -> Unit,
    busy: Boolean, run: (P3Request) -> Unit, dismiss: (() -> Unit)?,
) {
    fun request(action: P3Action) {
        if (!busy) review.request(action, maxOf(now, Instant.now()))?.let(run)
    }
    if (review.plan != null) {
        if (review.canDecide && !reviewed) {
            WfAction(R.string.wf_stage_verify_all, enabled = review.canApply(now), busy = busy) {
                if (!busy && review.canApply(maxOf(now, Instant.now()))) setReview(true)
            }
        } else if (review.canDecide) {
            WfAction(if (review.keepPaused) R.string.wf_plan_submit_paused else R.string.wf_plan_submit,
                enabled = review.canApply(now), busy = busy) {
                setReview(false)
                request(P3Action.APPLY)
            }
            WfAction(R.string.wf_plan_later, primary = false, enabled = !busy) { setReview(false) }
        }
        if (dismiss != null) WfAction(R.string.wf_plan_discard, primary = false, enabled = !busy, onClick = dismiss)
    }
    if (review.canQuery) {
        WfAction(R.string.wf_plan_query, primary = false, busy = busy) { request(P3Action.STATUS) }
        if (review.canDecide && review.trialDeadline?.isAfter(now) == true) {
            val label = when {
                review.keepPaused -> R.string.wf_plan_confirm_paused
                review.chain?.kind == P3Kind.TEST_CHAIN -> R.string.wf_plan_confirm_chain
                review.chain?.kind == P3Kind.EDIT_CHAIN -> R.string.wf_plan_confirm_edit
                else -> R.string.wf_plan_confirm
            }
            WfAction(label, enabled = review.canKeep(now), busy = busy) { request(P3Action.CONFIRM) }
            WfAction(if (review.keepPaused) R.string.wf_plan_rollback_paused else R.string.wf_plan_rollback,
                primary = false, busy = busy) { request(P3Action.ROLLBACK) }
        }
        if (dismiss != null && review.settled) {
            WfAction(R.string.wf_change_close_sync, primary = false, enabled = !busy, onClick = dismiss)
        }
    }
}
