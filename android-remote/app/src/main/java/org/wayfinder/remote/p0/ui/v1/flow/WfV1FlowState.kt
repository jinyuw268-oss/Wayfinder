package org.wayfinder.remote.p0.ui.v1.flow

import java.time.Instant
import org.wayfinder.remote.p0.P3Outcome
import org.wayfinder.remote.p0.P3Plan
import org.wayfinder.remote.p0.P3Reference
import org.wayfinder.remote.p0.PairReceipt
import org.wayfinder.remote.p0.QrPairing
import org.wayfinder.remote.p0.ui.v1.WfStrictOrdinals

internal sealed interface WfPairState {
    data object Scan : WfPairState

    /** Import has been parsed in the controller, not yet trusted by the administrator. */
    class ReviewIdentity private constructor(
        val origin: String, val issuer: String, val router: String,
        val fingerprint: String, val expiresAt: Instant,
    ) : WfPairState {
        override fun toString() = "[private pairing identity]"
        companion object {
            fun from(qr: QrPairing) = ReviewIdentity(
                qr.binding.origin.toASCIIString(), qr.binding.issuer.toASCIIString(),
                qr.binding.routerId, qr.binding.pin, qr.expires,
            )
        }
    }

    /** Only use a receipt from the verified remote pairing exchange. */
    class Waiting private constructor(
        val code: String, val device: String, val expiresAt: Instant,
        val alias: String, val requestedScope: List<String>,
    ) : WfPairState {
        override fun toString() = "[private pairing receipt]"
        companion object {
            fun from(receipt: PairReceipt) = Waiting(receipt.code, receipt.deviceId, receipt.expiresAt,
                receipt.alias, receipt.requestedScope)
        }
    }

    enum class Fault : WfPairState { CAMERA_PERMISSION, CAMERA_SETTINGS, CAMERA_CANCELED, EXPIRED, PIN_MISMATCH, CANCELED, ROUTER_REFUSED }
}

internal fun wfFingerprintText(fingerprint: String, spoken: Boolean): String =
    fingerprint.chunked(if (spoken) 1 else 8).joinToString(" ")

internal enum class WfPairIntent { BEGIN_SCAN, CAMERA_SETTINGS, CONFIRM_IDENTITY, DISCARD_SCAN, CHECK_APPROVAL, RETURN_TO_WELCOME }
internal enum class WfAccessRestriction { LOCKED, FROZEN, REVOKED, SESSION_EXPIRED, UNVERIFIED }
internal enum class WfRestrictionIntent { UNLOCK, OPEN_BROWSER, RECHECK, RETURN_TO_PAIRING }

/** Choices originate in the authorized response; UI does not generate IDs or accept typed alternatives. */
internal data class WfApprovedExitChoice(val label: String, val id: String)
internal data class WfReadOnlyImpact(
    val targetLabel: String, val before: String?, val after: String, val revision: Long, val requiredHops: Int,
    val ordinals: WfStrictOrdinals = WfStrictOrdinals(),
)

internal sealed interface WfMaintenanceState {
    enum class NotAvailable : WfMaintenanceState { MISSING_CAPABILITY, READ_ONLY_ROLE, OFFLINE, NEEDS_LOCAL }
    data class ReadOnlyImpact(val impact: WfReadOnlyImpact) : WfMaintenanceState
    /** The caller has verified this plan and its scope. A plain impact preview cannot promote to this. */
    data class SignedPreview(val plan: P3Plan) : WfMaintenanceState
    /** Receipt only from the verified channel. Transport loss retains the reference, not a final result. */
    data class Operation(
        val reference: P3Reference, val receipt: P3Outcome?,
        val transportReady: Boolean, val interrupted: Boolean,
    ) : WfMaintenanceState
}

internal enum class WfMaintenanceAction { VERIFY_APPLY, QUERY, KEEP, ROLLBACK }

internal sealed interface WfMaintenanceIntent {
    data class VerifyAndApply(val plan: P3Plan) : WfMaintenanceIntent
    data class CheckReceipt(val reference: P3Reference) : WfMaintenanceIntent
    data class KeepTrial(val reference: P3Reference) : WfMaintenanceIntent
    data class RollbackTrial(val reference: P3Reference) : WfMaintenanceIntent
}

internal fun wfPairActions(state: WfPairState, now: Instant, reviewed: Boolean): Set<WfPairIntent> = when (state) {
    WfPairState.Scan -> setOf(WfPairIntent.BEGIN_SCAN, WfPairIntent.RETURN_TO_WELCOME)
    is WfPairState.ReviewIdentity -> if (!state.expiresAt.isAfter(now)) {
        setOf(WfPairIntent.DISCARD_SCAN, WfPairIntent.BEGIN_SCAN)
    } else setOf(WfPairIntent.DISCARD_SCAN) + if (reviewed) setOf(WfPairIntent.CONFIRM_IDENTITY) else emptySet()
    is WfPairState.Waiting -> if (state.expiresAt.isAfter(now)) setOf(WfPairIntent.CHECK_APPROVAL, WfPairIntent.RETURN_TO_WELCOME)
        else setOf(WfPairIntent.BEGIN_SCAN, WfPairIntent.RETURN_TO_WELCOME)
    WfPairState.Fault.CAMERA_SETTINGS -> setOf(WfPairIntent.CAMERA_SETTINGS, WfPairIntent.RETURN_TO_WELCOME)
    WfPairState.Fault.CAMERA_PERMISSION, WfPairState.Fault.CAMERA_CANCELED, WfPairState.Fault.EXPIRED ->
        setOf(WfPairIntent.BEGIN_SCAN, WfPairIntent.RETURN_TO_WELCOME)
    else -> setOf(WfPairIntent.RETURN_TO_WELCOME)
}

internal fun wfRestrictionActions(state: WfAccessRestriction): Set<WfRestrictionIntent> = when (state) {
    WfAccessRestriction.LOCKED -> setOf(WfRestrictionIntent.UNLOCK)
    WfAccessRestriction.SESSION_EXPIRED -> setOf(WfRestrictionIntent.OPEN_BROWSER)
    WfAccessRestriction.UNVERIFIED -> setOf(WfRestrictionIntent.RECHECK)
    WfAccessRestriction.REVOKED -> setOf(WfRestrictionIntent.RETURN_TO_PAIRING)
    // Only the router can unfreeze; a recheck asks it again afterwards.
    WfAccessRestriction.FROZEN -> setOf(WfRestrictionIntent.RECHECK)
}

internal fun wfMaintenanceActions(
    state: WfMaintenanceState, now: Instant, reviewed: Boolean, busy: Boolean,
): Set<WfMaintenanceAction> {
    if (busy) return emptySet()
    return when (state) {
        is WfMaintenanceState.SignedPreview -> if (
            reviewed && state.plan.rows.isNotEmpty() && state.plan.expires.isAfter(now)
        ) setOf(WfMaintenanceAction.VERIFY_APPLY) else emptySet()
        is WfMaintenanceState.Operation -> {
            if (!state.transportReady) return emptySet()
            val receipt = state.receipt?.takeIf { it.id == state.reference.id && !state.interrupted }
            val deadline = receipt?.confirmBy
            if (receipt?.phase == "awaitingConfirmation" && deadline?.isAfter(now) == true &&
                !receipt.serverAt.isAfter(now.plusSeconds(10))) {
                setOf(WfMaintenanceAction.QUERY, WfMaintenanceAction.KEEP, WfMaintenanceAction.ROLLBACK)
            } else setOf(WfMaintenanceAction.QUERY)
        }
        is WfMaintenanceState.ReadOnlyImpact, is WfMaintenanceState.NotAvailable -> emptySet()
    }
}
