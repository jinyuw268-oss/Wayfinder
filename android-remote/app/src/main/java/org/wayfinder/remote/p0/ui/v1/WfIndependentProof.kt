package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.*

@Composable
internal fun WfIndependentProof(
    prompt: FactorPrompt, mode: RecoveryMode, live: () -> Boolean,
    sendFactor: (FactorPrompt, String) -> FactorSubmission, cancelFactor: (FactorPrompt) -> Unit,
) {
    val input = rememberRecoveryInput()
    var form by remember(prompt) { mutableStateOf(RecoveryFactorForm().at(Instant.now(), prompt.until)) }
    if (!form.active) {
        WfRecoveryStatus(if (form.accepted) R.string.wf_recovery_factor_received
            else R.string.wf_recovery_factor_inactive)
        return
    }
    WfSectionTitle(R.string.wf_recovery_challenge)
    WfV1Remaining(prompt.until)
    Text(stringResource(R.string.wf_recover_challenge_help))
    val site = prompt.webKeyOrigin
    val challenge = prompt.webKeyChallenge
    if (site != null && challenge != null) {
        WfPrivateValue(R.string.wf_recover_site, site, live)
        WfPrivateValue(R.string.wf_recover_challenge, challenge, live)
    } else {
        WfPrivateValue(R.string.wf_recover_challenge, prompt.channel, live, group = 8)
    }
    WfWriteOnlyField(input, enabled = true, invalid = form.formatError, title = R.string.wf_recover_factor_input,
        maxLength = 4096, errorText = R.string.wf_recovery_proof_format)
    if (form.formatError) WfAction(R.string.wf_recover_edit, primary = false) {
        input.clearRecoveryInput()
        form = form.edit()
    }
    Text(stringResource(wfEmergencyImpact(mode)))
    if (mode == RecoveryMode.REDEEM) Text(stringResource(R.string.wf_recover_invalidates))
    WfAction(R.string.wf_recover_send, enabled = input.text.length in 16..4096,
        danger = mode != RecoveryMode.CONFIRM, disabledReason = stringResource(R.string.wf_recover_factor_required)) {
        form = if (live()) form.at(Instant.now(), prompt.until).submit(input.text.toString()) {
            sendFactor(prompt, it)
        } else form.stop()
        if (!form.active) input.clearRecoveryInput()
    }
    WfAction(R.string.wf_recover_stop, primary = false) {
        input.clearRecoveryInput()
        form = form.stop()
        cancelFactor(prompt)
    }
}

/** Leaving the receipt removes it from the controller before a separate blank confirmation form appears. */
@Composable
internal fun WfSuccessorReview(
    flow: ProductRecoveryFlow, reply: RecoveryReply, live: () -> Boolean, dismissReceipt: () -> Unit,
) {
    val receipt = wfSuccessorToReview(flow, reply)
    val successor = receipt?.successor
    if (receipt == null || successor == null) {
        WfRecoveryStatus(R.string.wf_recovery_unknown)
        return
    }
    if (flow.phase == RecoveryPhase.RECOVERED) {
        if (receipt.revoked > 0) Text(stringResource(R.string.wf_recover_revoked, wfWholeNumber(receipt.revoked)))
        else Text(stringResource(R.string.wf_recover_verify_revocation))
    }
    Text(stringResource(R.string.wf_recover_keep_offline))
    WfPrivateValue(R.string.wf_recover_successor, successor, live, R.string.wf_recover_show)
    Text(stringResource(R.string.wf_recover_separate))
    WfAction(R.string.wf_recover_stored) { if (live()) dismissReceipt() }
    WfAction(R.string.wf_recover_hide, primary = false, onClick = dismissReceipt)
}
