package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.*

@StringRes
private fun recoveryStatus(phase: RecoveryPhase) = when (phase) {
    RecoveryPhase.IDLE -> R.string.wf_recovery_idle
    RecoveryPhase.REQUESTING -> R.string.wf_recovery_requesting
    RecoveryPhase.AWAITING_OLD -> R.string.wf_recovery_waiting
    RecoveryPhase.EXPIRED -> R.string.wf_recovery_expired
    RecoveryPhase.REPLACED -> R.string.wf_recovery_replaced
    RecoveryPhase.RECOVERED -> R.string.wf_recovery_recovered
    RecoveryPhase.REISSUED -> R.string.wf_recovery_reissued
    RecoveryPhase.SAVED -> R.string.wf_recovery_saved
    RecoveryPhase.UNCONFIRMED -> R.string.wf_recovery_unknown
    RecoveryPhase.STOPPED -> R.string.wf_recovery_stopped
}

@StringRes
private fun recoveryTitle(role: RecoveryRole) = when (role) {
    RecoveryRole.NEW_PHONE -> R.string.wf_recovery_new
    RecoveryRole.OLD_PHONE -> R.string.wf_recovery_old
    RecoveryRole.LOST_PHONE -> R.string.wf_recovery_lost
    RecoveryRole.NONE -> R.string.wf_recovery_title
}

@Composable
internal fun WfRecoveryStatus(@StringRes label: Int) {
    Text(stringResource(label), Modifier.semantics { liveRegion = LiveRegionMode.Polite })
}

/** Only this host owns disposal. A step change must not cancel the active protocol exchange. */
@Composable
internal fun WfV1Recovery(
    flow: ProductRecoveryFlow, busy: Boolean, awaiting: ReplacementReceipt?, reply: RecoveryReply?, factor: FactorPrompt?,
    select: (RecoveryRole) -> Unit, leave: () -> Unit, tick: () -> Unit,
    begin: (String, String) -> Unit, replace: (ReplacementApproval) -> Unit, recheck: () -> Unit,
    recover: (RecoveryMode, String, String, RecoveryFactorMode) -> Unit,
    sendFactor: (FactorPrompt, String) -> FactorSubmission, cancelFactor: (FactorPrompt) -> Unit,
    dismissReceipt: () -> Unit, existingFingerprint: () -> String?,
    binding: Binding? = null, sessionIdentity: Any? = null, oldPhoneOnly: Boolean = false,
    authorizedOldPhone: Boolean = false,
) {
    val latestLeave by rememberUpdatedState(leave)
    DisposableEffect(Unit) { onDispose { latestLeave() } }
    val bound = binding != null && sessionIdentity != null
    var cleared by remember(sessionIdentity) { mutableStateOf(false) }
    if (!oldPhoneOnly) {
        WfSectionTitle(R.string.wf_recovery_title)
        Text(stringResource(R.string.wf_recovery_home))
        Text(stringResource(R.string.wf_recovery_backup))
        Text(stringResource(R.string.wf_recovery_unavailable))
        if (cleared) WfRecoveryStatus(R.string.wf_recovery_cleared)
        for (role in listOf(RecoveryRole.NEW_PHONE, RecoveryRole.OLD_PHONE, RecoveryRole.LOST_PHONE)) {
            if (role == RecoveryRole.OLD_PHONE && !authorizedOldPhone) continue
            key(sessionIdentity, role) {
                val trigger = rememberWfReviewTrigger(flow.role == role, allowed = bound, ready = !busy)
                WfAction(recoveryTitle(role), primary = false, enabled = bound && !busy,
                    disabledReason = if (!bound) stringResource(R.string.wf_recovery_bind_first) else null,
                    focusRequester = trigger) {
                    cleared = false
                    select(role)
                }
            }
        }
    }
    if (flow.role == RecoveryRole.NONE) return
    val originalSession = remember(flow.role) { sessionIdentity }
    val originalBinding = remember(flow.role) { binding }
    val currentSession by rememberUpdatedState(sessionIdentity)
    val currentFlow by rememberUpdatedState(flow)
    val currentBusy by rememberUpdatedState(busy)
    val currentOldPhone by rememberUpdatedState(authorizedOldPhone)
    if (binding == null || sessionIdentity == null || originalSession !== sessionIdentity || binding != originalBinding ||
        (oldPhoneOnly && flow.role != RecoveryRole.OLD_PHONE) ||
        (flow.role == RecoveryRole.OLD_PHONE && !authorizedOldPhone)) {
        LaunchedEffect(Unit) { latestLeave() }
        return
    }
    val latestTick by rememberUpdatedState(tick)
    LaunchedEffect(flow.expires, flow.checkUntilElapsed) {
        while (flow.expires != null || flow.checkUntilElapsed != null) {
            latestTick()
            delay(250)
        }
    }
    val prompt = factor?.takeIf { wfFactorMode(flow) != null && busy }
    val step = if (prompt != null) R.string.wf_recovery_challenge else recoveryStatus(flow.phase)
    val deadline = prompt?.until ?: flow.expires
    val close = {
        if (prompt != null) cancelFactor(prompt)
        latestLeave()
    }
    WfReviewSheet(recoveryTitle(flow.role), close, fullPage = true, immediate = true,
        step = step, busy = busy && prompt == null, actions = {
            WfAction(if (busy) R.string.wf_recovery_stop_waiting else R.string.wf_recovery_close,
                primary = false, onClick = wfReviewDismiss(close))
        }) {
        WfPrivateSurface(deadline, dismiss = {
            cleared = true
            close()
        }) { open, end ->
            val live = {
                open() && currentSession === originalSession && currentFlow.serial == flow.serial &&
                    currentFlow.role == flow.role && currentBusy == (prompt != null) &&
                    (flow.role != RecoveryRole.OLD_PHONE || currentOldPhone)
            }
            WfRecoveryStatus(recoveryStatus(flow.phase))
            if (deadline == null) WfV1Remaining(end, secondsText = R.string.wf_private_seconds,
                expiredText = R.string.wf_private_expired)
            if (busy && prompt == null) {
                Text(stringResource(R.string.wf_recovery_wait_help))
            } else when (flow.role) {
                RecoveryRole.NEW_PHONE -> WfNewPhoneRecovery(flow, awaiting, live, begin, recheck, dismissReceipt)
                RecoveryRole.OLD_PHONE -> WfOldPhoneRecovery(live, existingFingerprint, replace)
                RecoveryRole.LOST_PHONE -> when {
                    prompt != null -> key(prompt) {
                        WfIndependentProof(prompt, requireNotNull(wfFactorMode(flow)), live, sendFactor, cancelFactor)
                    }
                    flow.phase == RecoveryPhase.SAVED -> {
                        if (flow.check == RecoveryCheck.UNVERIFIED) WfRecoveryStatus(R.string.wf_recovery_after_save)
                        WfAction(R.string.wf_recovery_check_saved) { if (live()) recheck() }
                    }
                    reply?.successor != null -> key(reply) {
                        WfSuccessorReview(flow, reply, live, dismissReceipt)
                    }
                    else -> WfEmergencyRecovery(binding, flow.phase, live, recover)
                }
                RecoveryRole.NONE -> Unit
            }
        }
    }
}
