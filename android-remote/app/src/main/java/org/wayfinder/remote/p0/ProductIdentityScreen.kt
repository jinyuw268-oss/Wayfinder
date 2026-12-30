package org.wayfinder.remote.p0

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import org.wayfinder.remote.p0.ui.v1.WfV1Recovery

internal class RecoveryDisplay(
    val flow: ProductRecoveryFlow, val busy: Boolean, val pending: ReplacementReceipt?,
    val reply: RecoveryReply?, val factor: FactorPrompt?, val fingerprint: String?,
    val binding: Binding, val identity: Any,
)

internal class RecoveryEvents(
    val select: (RecoveryRole) -> Unit, val leave: () -> Unit, val tick: () -> Unit,
    val begin: (String, String) -> Unit, val replace: (ReplacementApproval) -> Unit, val recheck: () -> Unit,
    val recover: (RecoveryMode, String, String, RecoveryFactorMode) -> Unit,
    val send: (FactorPrompt, String) -> FactorSubmission, val cancel: (FactorPrompt) -> Unit,
    val dismiss: () -> Unit,
)

internal class PhoneDisplay(
    val packet: P2ReadSnapshot, val waiting: Boolean, val revoker: String?, val available: Set<P2Capability>,
    val invite: ProductInvite?, val binding: Binding, val reviewOpen: Boolean, val status: String,
)

internal class PhoneEvents(
    val revoke: (ProductPhone) -> Unit, val recover: () -> Unit,
    val sendInvite: (String?) -> Unit, val discard: () -> Unit,
)

/** A handle to the same authorized presentation, without retaining the fingerprint. */
internal class OldPhoneOpener(val session: Any, val open: Boolean)

internal fun PhoneDisplay.oldPhoneOpener(recovery: RecoveryDisplay?): OldPhoneOpener? {
    if (recovery == null || recovery.binding != binding || recovery.fingerprint?.matches(fullDeviceId) != true)
        return null
    return when (recovery.flow.role) {
        RecoveryRole.NONE -> OldPhoneOpener(recovery.identity, open = false)
        RecoveryRole.OLD_PHONE -> OldPhoneOpener(recovery.identity, open = true)
        else -> null
    }
}

@Composable
internal fun ProductPhones(
    view: PhoneDisplay, events: PhoneEvents, recovery: RecoveryDisplay?, recoveryEvents: RecoveryEvents,
) {
    ProductPhoneControls(view.packet, view.waiting, view.revoker, view.available, events.revoke, events.recover,
        view.oldPhoneOpener(recovery))
    view.invite?.let { invite ->
        ProductInviteControls(invite, view.binding, view.waiting, events.sendInvite, events.discard, view.reviewOpen)
    }
    if (recovery?.flow?.role == RecoveryRole.OLD_PHONE)
        ProductRecoveryControls(recovery, recoveryEvents, oldPhoneOnly = true)
    Text(view.status)
}

@Composable
internal fun ProductRecoveryControls(view: RecoveryDisplay, events: RecoveryEvents, oldPhoneOnly: Boolean = false) {
    WfV1Recovery(view.flow, view.busy, view.pending, view.reply, view.factor,
        existingFingerprint = { view.fingerprint?.takeIf { view.flow.role == RecoveryRole.OLD_PHONE } },
        binding = view.binding, sessionIdentity = view.identity, oldPhoneOnly = oldPhoneOnly,
        authorizedOldPhone = view.fingerprint != null, select = events.select, leave = events.leave, tick = events.tick,
        begin = events.begin, replace = events.replace, recheck = events.recheck, recover = events.recover,
        sendFactor = events.send, cancelFactor = events.cancel, dismissReceipt = events.dismiss)
}
