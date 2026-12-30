package org.wayfinder.remote.p0.ui.v1

import java.time.Duration
import java.time.Instant
import org.wayfinder.remote.p0.ProductRecoveryFlow
import org.wayfinder.remote.p0.RecoveryAction
import org.wayfinder.remote.p0.RecoveryMode
import org.wayfinder.remote.p0.RecoveryPhase
import org.wayfinder.remote.p0.RecoveryReply
import org.wayfinder.remote.p0.RecoveryRole
import org.wayfinder.remote.p0.ReplacementReceipt
import org.wayfinder.remote.p0.fullDeviceId
import org.wayfinder.remote.p0.privateObjectId
import org.wayfinder.remote.p0.shorterProof
import org.wayfinder.remote.p0.validInvitation
import org.wayfinder.remote.p0.validReplacementOperationId

/** This limit belongs only to the open screen. It never determines a server-side credential's validity. */
internal const val WF_PRIVATE_WINDOW_MS = 300_000L
internal const val WF_CHARACTER_WINDOW_MS = 10_000L

/** Reject either clock expiring. A stopped window cannot be reopened by gaining focus again. */
internal class WfPrivateWindow(opened: Instant, private val start: Long, until: Instant?) {
    private val lifetime = until?.let {
        Duration.between(opened, it.coerceIn(opened, opened.plusMillis(WF_PRIVATE_WINDOW_MS))).toMillis()
    } ?: WF_PRIVATE_WINDOW_MS
    val displayUntil: Instant = opened.plusMillis(lifetime.coerceAtLeast(0))
    private var closed = false

    fun usable(now: Instant, elapsed: Long): Boolean =
        !closed && start >= 0 && elapsed >= start && elapsed - start < lifetime && now.isBefore(displayUntil)

    fun close(): Boolean {
        if (closed) return false
        closed = true
        return true
    }
}

/** Only position and a short-lived timestamp, never the selected character. */
internal data class WfCharacterSelection(val index: Int, val selectedAt: Long) {
    fun active(length: Int, elapsed: Long): Boolean =
        index in 0 until length && selectedAt >= 0 && elapsed >= selectedAt &&
            elapsed - selectedAt < WF_CHARACTER_WINDOW_MS
}

internal fun wfSelectedCharacter(
    value: String, selection: WfCharacterSelection?, elapsed: Long, permitted: Boolean,
): Char? {
    if (!permitted || selection?.active(value.length, elapsed) != true) return null
    return value[selection.index].takeIf { it in '!'..'~' }
}

internal fun wfReplacementToReview(
    flow: ProductRecoveryFlow, receipt: ReplacementReceipt?, now: Instant,
): ReplacementReceipt? = receipt?.takeIf {
    flow.role == RecoveryRole.NEW_PHONE && flow.phase == RecoveryPhase.AWAITING_OLD &&
        flow.action == null && flow.expires == it.expires && now.isBefore(it.expires) &&
        validReplacementOperationId(it.id) && fullDeviceId.matches(it.device) && shorterProof.matches(it.code) &&
        it.scope.size in 1..64 && it.scope.distinct().sorted() == it.scope && it.scope.all(privateObjectId::matches)
}

internal fun wfSuccessorToReview(flow: ProductRecoveryFlow, reply: RecoveryReply?): RecoveryReply? =
    reply?.takeIf {
        flow.role == RecoveryRole.LOST_PHONE && flow.action == null && fullDeviceId.matches(it.device) &&
            it.successor?.let(::validInvitation) == true &&
            when (flow.phase) {
                RecoveryPhase.RECOVERED -> it.outcome == "recovered" && it.revoked in 0..64
                RecoveryPhase.REISSUED -> it.outcome == "reissued" && it.revoked == 0
                else -> false
            }
    }

internal fun wfFactorMode(flow: ProductRecoveryFlow): RecoveryMode? {
    if (flow.role != RecoveryRole.LOST_PHONE || flow.phase != RecoveryPhase.REQUESTING) return null
    return when (flow.action) {
        RecoveryAction.REDEEM -> RecoveryMode.REDEEM
        RecoveryAction.REISSUE -> RecoveryMode.REISSUE
        RecoveryAction.CONFIRM -> RecoveryMode.CONFIRM
        else -> null
    }
}
