package org.wayfinder.remote.p0

import android.os.SystemClock
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.flow.WfPhoneFingerprint
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfTime
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

@Composable
internal fun ProductInviteControls(
    invite: ProductInvite, binding: Binding, busy: Boolean, send: (String?) -> Unit, discard: () -> Unit,
    reviewOpen: Boolean = false,
) {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch ?: return
    key(epoch, invite) {
        val receipt = invite.receipt
        val deadline = remember { invite.displayUntil(Instant.now(), SystemClock.elapsedRealtime()) }
        val now = productAccessNow(deadline, serverDeadline = receipt != null)
        if (deadline.isAfter(now) && invite.valid(Instant.now(), SystemClock.elapsedRealtime())) {
            fun submit(code: String?) {
                if (!busy && foreground.current(epoch) && invite.valid(Instant.now(), SystemClock.elapsedRealtime()))
                    send(code)
            }
            WfContentCard {
                WfSectionTitle(R.string.wf_access_replace)
                WfFieldValue(R.string.wf_access_old_name, registeredPhoneLabel(invite.lost.id, invite.lost.alias))
                WfPhoneFingerprint(R.string.wf_access_old_id, invite.lost.id)
                if (receipt == null) {
                    Text(stringResource(R.string.wf_access_after_loss, wfWholeNumber(10)))
                    WfV1Remaining(deadline, now = now)
                    WfAction(R.string.wf_access_issue, busy = busy) { submit(null) }
                } else {
                    WfFieldValue(R.string.wf_v1f_expiry_label, wfTime(receipt.expiresAt))
                    WfV1Remaining(deadline, now = now)
                    ProductViewerScope(receipt.scope)
                    IssuedInvite(binding, receipt, busy, reviewOpen, ::submit)
                }
                WfAction(R.string.wf_access_forget, primary = false, busy = busy, onClick = discard)
                Text(stringResource(R.string.wf_access_forget_effect))
            }
        }
    }
}

@Composable
internal fun ProductViewerScope(scope: List<String>) {
    WfFieldValue(R.string.wf_access_viewer_scope,
        scope.joinToString(stringResource(R.string.wf_review_scope_join), transform = ::wfIsolated))
}

internal const val PRODUCT_CODE_SIZE = 8

internal fun productApprovalCode(value: CharSequence): String? {
    if (value.length != PRODUCT_CODE_SIZE || value.any { it !in "0123456789abcdefABCDEF" }) return null
    return value.toString().lowercase().takeIf(inviteConfirmationCode::matches)
}

@Composable
private fun IssuedInvite(
    binding: Binding, receipt: InviteReceipt, busy: Boolean, reviewOpen: Boolean, submit: (String) -> Unit,
) {
    var reveal by remember(busy) { mutableStateOf(false) }
    val input = rememberAccessInput()
    val valid = productApprovalCode(input.text) != null
    // The submitted code has been erased. Once the request ends, its button
    // is disabled, so return to the matching input if this invitation still exists.
    var reviewing by remember { mutableStateOf(false) }
    SideEffect { reviewing = reviewOpen || reviewing && busy }
    val target = rememberWfReviewTrigger(reviewOpen || reviewing && busy)
    Text(stringResource(R.string.wf_access_in_person, wfWholeNumber(PRODUCT_INVITATION_SIZE)))
    WfAction(
        if (reveal) R.string.wf_access_hide else R.string.wf_access_show,
        primary = false, busy = busy,
    ) { reveal = !reveal }
    if (reveal && !busy) ProductInviteDisplay(binding, receipt)
    Text(stringResource(R.string.wf_access_check_in_person, wfWholeNumber(PRODUCT_CODE_SIZE)))
    val hint = stringResource(R.string.wf_access_code_hint, wfWholeNumber(PRODUCT_CODE_SIZE))
    ProductAccessSecret(
        input, R.string.wf_access_new_code, PRODUCT_CODE_SIZE, !busy,
        if (input.text.isNotEmpty() && !valid) hint else null, target,
    )
    WfAction(R.string.wf_access_check_new, valid, busy = busy,
        disabledReason = if (input.text.isEmpty()) hint else null) {
        val entered = productApprovalCode(input.text) ?: return@WfAction
        input.eraseAccessInput()
        reveal = false
        submit(entered)
    }
}
