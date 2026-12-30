package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.*

@Composable
internal fun WfRecoveryAlias(value: String, edit: (String) -> Unit) {
    OutlinedTextField(value, { if (it.length <= 80) edit(it) },
        label = { Text(stringResource(R.string.wf_swap_alias)) },
        modifier = Modifier.fillMaxWidth(), singleLine = true)
}

@Composable
internal fun WfRecoveryReviewHeading() {
    val focus = remember { FocusRequester() }
    WfSectionTitle(R.string.wf_swap_review, Modifier.focusRequester(focus).focusable())
    LaunchedEffect(Unit) { focus.requestFocus() }
}

@Composable
internal fun WfNewPhoneRecovery(
    flow: ProductRecoveryFlow, awaiting: ReplacementReceipt?, live: () -> Boolean,
    begin: (String, String) -> Unit, recheck: () -> Unit, dismissReceipt: () -> Unit,
) {
    Text(stringResource(R.string.wf_swap_new_help))
    val receipt = wfReplacementToReview(flow, awaiting, Instant.now())
    if (receipt != null) key(receipt) {
        WfSectionTitle(R.string.wf_swap_in_person)
        WfV1Remaining(receipt.expires)
        WfPrivateValue(R.string.wf_swap_operation, receipt.id, live)
        WfPrivateValue(R.string.wf_v1f_new_device, receipt.device, live, group = 8)
        WfPrivateValue(R.string.wf_swap_code, receipt.code, live, group = 4)
        WfSectionTitle(R.string.wf_swap_requested_scope)
        for (id in receipt.scope) Text(wfIsolated(id))
        WfAction(R.string.wf_swap_hide_receipt, primary = false, onClick = dismissReceipt)
    } else if (flow.phase == RecoveryPhase.IDLE || flow.phase == RecoveryPhase.EXPIRED) {
        val previous = rememberRecoveryInput()
        var alias by remember { mutableStateOf("") }
        val old = previous.text.toString().lowercase()
        val ready = fullDeviceId.matches(old) && validDeviceAlias(alias.trim())
        WfWriteOnlyField(previous, enabled = true, invalid = false, title = R.string.wf_swap_old_id, maxLength = 64)
        WfRecoveryAlias(alias) { alias = it }
        WfAction(R.string.wf_swap_begin, enabled = ready, disabledReason = stringResource(R.string.wf_swap_ready)) {
            val current = previous.text.toString().lowercase()
            if (live() && current == old && fullDeviceId.matches(current) && validDeviceAlias(alias.trim())) {
                val name = alias.trim()
                previous.clearRecoveryInput()
                alias = ""
                begin(current, name)
            }
        }
    } else if (flow.phase == RecoveryPhase.AWAITING_OLD) {
        Text(stringResource(R.string.wf_swap_hidden))
    }
    val check = when (flow.check) {
        RecoveryCheck.NOT_CHECKED -> R.string.wf_recovery_check_none
        RecoveryCheck.CHECKING -> R.string.wf_recovery_checking
        RecoveryCheck.UNVERIFIED -> R.string.wf_recovery_check_failed
        RecoveryCheck.VERIFIED -> R.string.wf_recovery_check_ok
        RecoveryCheck.EXPIRED -> R.string.wf_recovery_check_expired
    }
    if (flow.check != RecoveryCheck.VERIFIED) WfRecoveryStatus(check)
    WfAction(R.string.wf_swap_recheck, primary = false, enabled = flow.action == null) {
        if (live()) recheck()
    }
}

@Composable
internal fun WfOldPhoneRecovery(
    live: () -> Boolean, existingFingerprint: () -> String?, replace: (ReplacementApproval) -> Unit,
) {
    val current = remember { existingFingerprint()?.takeIf(fullDeviceId::matches) }
    if (current == null) {
        WfRecoveryStatus(R.string.wf_swap_no_identity)
        return
    }
    val operation = rememberRecoveryInput()
    val next = rememberRecoveryInput()
    val code = rememberRecoveryInput()
    val gate = remember { P4ConsentGate() }
    var ticket by remember { mutableStateOf<P4ConsentGate.Ticket.Swap?>(null) }
    var changed by remember { mutableStateOf(false) }
    fun clear() {
        gate.invalidate()
        ticket = null
        operation.clearRecoveryInput()
        next.clearRecoveryInput()
        code.clearRecoveryInput()
    }
    DisposableEffect(gate) { onDispose { gate.invalidate() } }
    if (changed) {
        WfRecoveryStatus(R.string.wf_swap_no_identity)
        return
    }
    val exact = ticket
    if (exact == null) {
        WfPrivateValue(R.string.wf_v1f_device, current, live, R.string.wf_swap_show_local, group = 8)
        Text(stringResource(R.string.wf_swap_old_help))
        WfWriteOnlyField(operation, true, false, R.string.wf_swap_operation, 64)
        WfWriteOnlyField(next, true, false, R.string.wf_swap_new_id, 64)
        WfWriteOnlyField(code, true, false, R.string.wf_swap_code, 8)
        val ready = validReplacementOperationId(operation.text.toString()) &&
            fullDeviceId.matches(next.text.toString().lowercase()) &&
            next.text.toString().lowercase() != current && shorterProof.matches(code.text.toString().lowercase())
        WfAction(R.string.wf_swap_view, enabled = ready, disabledReason = stringResource(R.string.wf_swap_inputs)) {
            if (live() && current == existingFingerprint()) {
                val approval = gate.swap(operation.text.toString(), next.text.toString().lowercase(),
                    code.text.toString().lowercase())
                if (approval != null && approval.approval.newDevice != current) {
                    ticket = approval
                    operation.clearRecoveryInput()
                    next.clearRecoveryInput()
                    code.clearRecoveryInput()
                } else gate.invalidate()
            } else {
                clear()
                changed = true
            }
        }
    } else {
        WfRecoveryReviewHeading()
        Text(stringResource(R.string.wf_swap_impact))
        WfPrivateValue(R.string.wf_swap_operation, exact.approval.operation, live)
        WfPrivateValue(R.string.wf_v1f_new_device, exact.approval.newDevice, live, group = 8)
        WfPrivateValue(R.string.wf_swap_code, exact.approval.code, live, group = 4)
        WfAction(R.string.wf_swap_approve, danger = true) {
            if (live() && current == existingFingerprint() && ticket === exact && gate.take(exact, busy = !live())) {
                clear()
                replace(exact.approval)
            } else {
                clear()
                changed = true
            }
        }
        WfAction(R.string.wf_swap_cancel, primary = false, onClick = ::clear)
    }
}
