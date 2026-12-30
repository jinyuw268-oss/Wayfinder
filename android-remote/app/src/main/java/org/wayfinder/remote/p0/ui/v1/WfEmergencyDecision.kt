package org.wayfinder.remote.p0.ui.v1

import org.wayfinder.remote.p0.P4ConsentGate
import org.wayfinder.remote.p0.RecoveryFactorMode
import org.wayfinder.remote.p0.RecoveryMode
import org.wayfinder.remote.p0.validDeviceAlias
import org.wayfinder.remote.p0.validInvitation

/** No offline code or independent proof is part of this one-use review.
 * The input is unmounted while reviewing. Returning to edit clears it and cancels the decision. */
internal class WfEmergencyDecision(
    val mode: RecoveryMode, val factor: RecoveryFactorMode,
    val approval: P4ConsentGate.Ticket.Recover?,
) {
    override fun toString() = "[private emergency decision]"
}

internal class WfEmergencyGate {
    private val consent = P4ConsentGate()
    private var current: WfEmergencyDecision? = null

    fun cancel() {
        current = null
        consent.invalidate()
    }

    fun review(mode: RecoveryMode, factor: RecoveryFactorMode, alias: String, code: String): WfEmergencyDecision? {
        cancel()
        if (!wfEmergencyReady(mode, alias, code)) return null
        val approval = if (mode == RecoveryMode.REDEEM)
            consent.recovery(alias, validInvitation(code), factor) ?: return null else null
        return WfEmergencyDecision(mode, factor, approval).also { current = it }
    }

    fun consume(decision: WfEmergencyDecision, live: Boolean, code: String): Boolean {
        if (current !== decision) return false
        current = null
        val alias = decision.approval?.alias.orEmpty()
        val ok = live && wfEmergencyReady(decision.mode, alias, code) &&
            (decision.approval == null || consent.take(decision.approval, busy = !live))
        consent.invalidate()
        return ok
    }

    override fun toString() = "[private emergency review]"
}

internal fun wfEmergencyReady(mode: RecoveryMode, alias: String, code: String): Boolean = when (mode) {
    RecoveryMode.REDEEM -> validDeviceAlias(alias) && validInvitation(code)
    RecoveryMode.REISSUE -> alias.isEmpty() && code.isEmpty()
    RecoveryMode.CONFIRM -> alias.isEmpty() && validInvitation(code)
}
