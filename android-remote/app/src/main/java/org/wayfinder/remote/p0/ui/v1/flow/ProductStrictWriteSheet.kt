package org.wayfinder.remote.p0.ui.v1.flow

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.PRODUCT_OBSERVATION_SECONDS
import org.wayfinder.remote.p0.ProductActionBlock
import org.wayfinder.remote.p0.ProductWriteReply
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.productObservationFresh
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfReviewStatus
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.WfStrictOrdinals
import org.wayfinder.remote.p0.ui.v1.wfOrdinalLabel
import org.wayfinder.remote.p0.ui.v1.wfReviewNeedsPage
import org.wayfinder.remote.p0.ui.v1.wfReviewTime
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

/** Labels must come from the same approved catalog: never expose the opaque routing identifiers. */
internal data class ProductStrictWriteLabels(val target: String, val before: String?, val after: String?) {
    internal val complete: Boolean
        get() = target.isNotBlank() && !before.isNullOrBlank() && !after.isNullOrBlank() && before != after
}

internal class WfStrictCaptions(val target: String, val before: String, val after: String)

@Composable
internal fun wfStrictCaptions(
    target: String, before: String?, after: String?, ordinals: WfStrictOrdinals,
): WfStrictCaptions {
    val missing = stringResource(R.string.wf_psw_missing)
    return WfStrictCaptions(
        if (target.isBlank()) missing else wfOrdinalLabel(target, ordinals.target),
        if (before.isNullOrBlank()) missing else wfOrdinalLabel(before, ordinals.before),
        if (after.isNullOrBlank()) missing else wfOrdinalLabel(after, ordinals.after),
    )
}

internal enum class ProductTrialProtection { READY, BLOCKED }

/**
 * The caller owns this operation across sheet dismissal. It must validate the preview against
 * trusted read-only impact, mark a trial requested before dispatch, and set outcomeUnknown
 * after any possibly dispatched mutation without a definitive reply. Clear uncertainty only
 * with a freshly verified matching receipt. Permission booleans describe the current session.
 */
internal data class ProductStrictWriteSheetState(
    val preview: ProductWriteReply.Preview,
    val labels: ProductStrictWriteLabels,
    val receipt: ProductWriteReply.Receipt? = null,
    val canWrite: Boolean,
    val canQuery: Boolean,
    val trialRequested: Boolean = false,
    val outcomeUnknown: Boolean = false,
    val protection: ProductTrialProtection? = null,
    val protectedAt: Instant? = null,
    val blockReason: ProductActionBlock? = null,
    val ordinals: WfStrictOrdinals = WfStrictOrdinals(),
)

internal sealed interface ProductStrictWriteIntent {
    data class RequestTrial(val preview: ProductWriteReply.Preview) : ProductStrictWriteIntent
    data class QueryReceipt(val preview: ProductWriteReply.Preview) : ProductStrictWriteIntent
    data class KeepTrial(val preview: ProductWriteReply.Preview, val receipt: ProductWriteReply.Receipt) : ProductStrictWriteIntent
    data class RollbackTrial(val preview: ProductWriteReply.Preview, val receipt: ProductWriteReply.Receipt) : ProductStrictWriteIntent
}

internal enum class ProductStrictWriteStatus {
    PREVIEW, PREVIEW_EXPIRED, UNKNOWN, NO_TRIAL, PREPARING, TRIAL, TRIAL_EXPIRED,
    COMMITTING, ROLLING_BACK, CONFIRMED, ROLLED_BACK, NEEDS_LOCAL, EXPIRED, CONFLICT,
}

internal data class ProductStrictWriteControls(
    val status: ProductStrictWriteStatus,
    val requestTrial: Boolean = false,
    val queryReceipt: Boolean = false,
    val decideTrial: Boolean = false,
    val rollbackTrial: Boolean = false,
    val countdown: Instant? = null,
)

internal fun ProductStrictWriteSheetState.controls(now: Instant): ProductStrictWriteControls {
    val current = receipt?.takeIf { it.operationId == preview.operationId }
    val started = trialRequested || receipt != null || outcomeUnknown
    if (!started) {
        val valid = preview.expiresAt.isAfter(now)
        return ProductStrictWriteControls(
            if (valid) ProductStrictWriteStatus.PREVIEW else ProductStrictWriteStatus.PREVIEW_EXPIRED,
            requestTrial = valid && canWrite && labels.complete && blockReason == null,
            countdown = preview.expiresAt.takeIf { valid },
        )
    }
    val status = if (outcomeUnknown || current == null) ProductStrictWriteStatus.UNKNOWN else when (current.phase) {
        "preview" -> ProductStrictWriteStatus.NO_TRIAL
        "preparing" -> ProductStrictWriteStatus.PREPARING
        "awaitingConfirmation" -> when {
            current.confirmBy == null || !current.confirmBy.isAfter(current.at) -> ProductStrictWriteStatus.UNKNOWN
            current.confirmBy.isAfter(now) -> ProductStrictWriteStatus.TRIAL
            else -> ProductStrictWriteStatus.TRIAL_EXPIRED
        }
        "committing" -> ProductStrictWriteStatus.COMMITTING
        "rollingBack" -> ProductStrictWriteStatus.ROLLING_BACK
        "confirmed" -> ProductStrictWriteStatus.CONFIRMED
        "rolledBack" -> ProductStrictWriteStatus.ROLLED_BACK
        "needsLocal" -> ProductStrictWriteStatus.NEEDS_LOCAL
        "expired" -> ProductStrictWriteStatus.EXPIRED
        "conflict" -> ProductStrictWriteStatus.CONFLICT
        else -> ProductStrictWriteStatus.UNKNOWN
    }
    val pending = status == ProductStrictWriteStatus.TRIAL && trialRequested && canWrite && labels.complete
    return ProductStrictWriteControls(
        status,
        queryReceipt = canQuery,
        decideTrial = pending && protection != null && blockReason == null &&
            productObservationFresh(protectedAt, now, now),
        rollbackTrial = pending,
        countdown = current?.confirmBy?.takeIf { status == ProductStrictWriteStatus.TRIAL },
    )
}

/** Rendering never performs a write. All callbacks are persisted and freshly authorized by the host. */
@Composable
internal fun ProductStrictWriteSheet(
    state: ProductStrictWriteSheetState,
    busy: Boolean,
    close: () -> Unit,
    send: (ProductStrictWriteIntent) -> Unit,
) {
    var reviewed by remember(state.preview, state.labels, state.canWrite) { mutableStateOf(false) }
    var mutationDispatched by remember(state.preview, state.receipt, state.trialRequested, state.outcomeUnknown, busy) {
        mutableStateOf(false)
    }
    val trialDeadline = state.receipt?.takeIf {
        !state.outcomeUnknown && it.operationId == state.preview.operationId && it.phase == "awaitingConfirmation" &&
            it.confirmBy?.isAfter(it.at) == true
    }?.confirmBy
    val previewDeadline = state.preview.expiresAt.takeIf {
        !state.trialRequested && state.receipt == null && !state.outcomeUnknown
    }
    val guardExpiry = state.protectedAt?.takeIf { trialDeadline != null }
        ?.plusSeconds(PRODUCT_OBSERVATION_SECONDS)?.plusMillis(1)
    val now = wfReviewTime(previewDeadline, trialDeadline, guardExpiry)
    val controls = state.controls(now)

    fun requestTrial() {
        if (reviewed && !busy && !mutationDispatched && state.controls(maxOf(now, Instant.now())).requestTrial) {
            mutationDispatched = true
            send(ProductStrictWriteIntent.RequestTrial(state.preview))
        }
    }

    fun decide(keep: Boolean) {
        val receipt = state.receipt ?: return
        val latest = state.controls(maxOf(now, Instant.now()))
        if (!busy && !mutationDispatched && (if (keep) latest.decideTrial else latest.rollbackTrial)) {
            mutationDispatched = true
            send(if (keep) ProductStrictWriteIntent.KeepTrial(state.preview, receipt)
                else ProductStrictWriteIntent.RollbackTrial(state.preview, receipt))
        }
    }

    val dispatched = busy || mutationDispatched
    val confirm = reviewed && controls.status == ProductStrictWriteStatus.PREVIEW
    val title = if (confirm) R.string.wf_psw_second_title else R.string.wf_psw_title
    val captions = with(state.labels) { wfStrictCaptions(target, before, after, state.ordinals) }
    val long = wfReviewNeedsPage(1, captions.target, captions.before, captions.after)
    WfReviewSheet(
        title, close, fullPage = long, step = controls.status.ordinal * 2 + if (confirm) 1 else 0,
        busy = dispatched, immediate = state.outcomeUnknown || !state.canQuery,
        actions = {
            if (controls.requestTrial) {
                WfAction(if (reviewed) R.string.wf_psw_trial_start else R.string.wf_psw_review,
                    busy = dispatched) {
                    if (reviewed) requestTrial()
                    else if (!dispatched && state.controls(maxOf(now, Instant.now())).requestTrial) reviewed = true
                }
            }
            if (controls.decideTrial) WfAction(R.string.wf_psw_keep, busy = dispatched) { decide(keep = true) }
            if (controls.rollbackTrial) {
                WfAction(R.string.wf_psw_rollback, primary = false, busy = dispatched) { decide(keep = false) }
            }
            if (controls.queryReceipt) {
                WfAction(R.string.wf_psw_query, primary = false, busy = dispatched) {
                    if (!busy && !mutationDispatched && state.controls(maxOf(now, Instant.now())).queryReceipt) {
                        send(ProductStrictWriteIntent.QueryReceipt(state.preview))
                    }
                }
            }
            WfAction(R.string.wf_psw_close, primary = false, onClick = wfReviewDismiss(close))
        },
    ) {
        WfContentCard {
            Text(stringResource(R.string.wf_psw_target, captions.target))
            Text(stringResource(R.string.wf_psw_before, captions.before))
            Text(stringResource(R.string.wf_psw_after, captions.after))
            Text(stringResource(R.string.wf_change_operation, wfIsolated(state.preview.operationId)))
            Text(stringResource(R.string.wf_psw_revision, state.preview.revision))
            Text(pluralStringResource(R.plurals.wf_psw_hops, state.preview.hops, wfWholeNumber(state.preview.hops)))
        }
        WfReviewStatus(stringResource(controls.status.message()), alert = controls.status in setOf(
            ProductStrictWriteStatus.NEEDS_LOCAL, ProductStrictWriteStatus.CONFLICT, ProductStrictWriteStatus.UNKNOWN,
        ))
        if (controls.status == ProductStrictWriteStatus.TRIAL) {
            val protection = state.protection.takeIf { productObservationFresh(state.protectedAt, now, now) }
            WfReviewStatus(stringResource(when (protection) {
                ProductTrialProtection.BLOCKED -> R.string.wf_psw_protected_block
                ProductTrialProtection.READY -> R.string.wf_psw_protected_ready
                null -> if (state.labels.complete) R.string.wf_psw_needs_read else R.string.wf_psw_readonly
            }), alert = protection != ProductTrialProtection.READY)
        }
        if (confirm) Text(stringResource(R.string.wf_psw_second_body))
        when (controls.status) {
            ProductStrictWriteStatus.TRIAL, ProductStrictWriteStatus.TRIAL_EXPIRED ->
                WfV1Remaining(trialDeadline, now = now, secondsText = R.string.wf_psw_trial_time)
            ProductStrictWriteStatus.PREVIEW, ProductStrictWriteStatus.PREVIEW_EXPIRED ->
                WfV1Remaining(state.preview.expiresAt, now = now, secondsText = R.string.wf_psw_preview_time)
            else -> Unit
        }
        if (controls.status == ProductStrictWriteStatus.PREVIEW || controls.status == ProductStrictWriteStatus.TRIAL) {
            state.blockReason?.let { WfReviewStatus(stringResource(it.message), alert = true) }
            if (!state.canWrite) {
                Text(stringResource(R.string.wf_psw_no_permission))
            } else if (!state.labels.complete && controls.status == ProductStrictWriteStatus.PREVIEW) {
                Text(stringResource(R.string.wf_psw_unlabeled))
            }
        }
        if (dispatched) Text(stringResource(R.string.wf_psw_in_flight))
    }
}

private fun ProductStrictWriteStatus.message(): Int = when (this) {
    ProductStrictWriteStatus.PREVIEW -> R.string.wf_psw_preview
    ProductStrictWriteStatus.PREVIEW_EXPIRED -> R.string.wf_psw_preview_expired
    ProductStrictWriteStatus.UNKNOWN -> R.string.wf_psw_unknown
    ProductStrictWriteStatus.NO_TRIAL -> R.string.wf_psw_no_trial
    ProductStrictWriteStatus.PREPARING -> R.string.wf_psw_preparing
    ProductStrictWriteStatus.TRIAL -> R.string.wf_psw_trial
    ProductStrictWriteStatus.TRIAL_EXPIRED -> R.string.wf_psw_trial_expired
    ProductStrictWriteStatus.COMMITTING -> R.string.wf_psw_committing
    ProductStrictWriteStatus.ROLLING_BACK -> R.string.wf_psw_rolling_back
    ProductStrictWriteStatus.CONFIRMED -> R.string.wf_psw_confirmed
    ProductStrictWriteStatus.ROLLED_BACK -> R.string.wf_psw_rolled_back
    ProductStrictWriteStatus.NEEDS_LOCAL -> R.string.wf_psw_needs_local
    ProductStrictWriteStatus.EXPIRED -> R.string.wf_psw_expired
    ProductStrictWriteStatus.CONFLICT -> R.string.wf_psw_conflict
}
