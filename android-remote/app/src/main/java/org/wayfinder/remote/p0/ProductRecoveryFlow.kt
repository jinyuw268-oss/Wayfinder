package org.wayfinder.remote.p0

import java.time.Instant

internal enum class RecoveryRole { NONE, NEW_PHONE, OLD_PHONE, LOST_PHONE }
internal enum class RecoveryAction { NEW, OLD, CHECK, REDEEM, REISSUE, CONFIRM }
internal enum class RecoveryPhase { IDLE, REQUESTING, AWAITING_OLD, EXPIRED, REPLACED, RECOVERED, REISSUED, SAVED, UNCONFIRMED, STOPPED }
internal enum class RecoveryCheck { NOT_CHECKED, CHECKING, UNVERIFIED, VERIFIED, EXPIRED }

/** Presentation only. No codes, device identifiers, proofs, credentials or protocol challenges.
 * Action tickets are local one-use correlation markers, never remote authorization. */
internal data class ProductRecoveryFlow(
    val role: RecoveryRole = RecoveryRole.NONE,
    val phase: RecoveryPhase = RecoveryPhase.IDLE,
    val serial: Long = 0,
    val action: RecoveryAction? = null,
    val expires: Instant? = null,
    val check: RecoveryCheck = RecoveryCheck.NOT_CHECKED,
    val checkUntilElapsed: Long? = null,
    val scope: List<String> = emptyList(),
) {
    fun select(next: RecoveryRole) = ProductRecoveryFlow(role = next, serial = serial + 1)
    fun clear() = ProductRecoveryFlow(serial = serial + 1)
    fun start(next: RecoveryAction): ProductRecoveryFlow? {
        if (action != null || (next == RecoveryAction.NEW && phase == RecoveryPhase.AWAITING_OLD)) return null
        val permitted = when (next) {
            RecoveryAction.NEW -> role == RecoveryRole.NEW_PHONE
            RecoveryAction.CHECK -> role == RecoveryRole.NEW_PHONE ||
                (role == RecoveryRole.LOST_PHONE && phase == RecoveryPhase.SAVED)
            RecoveryAction.OLD -> role == RecoveryRole.OLD_PHONE
            else -> role == RecoveryRole.LOST_PHONE
        }
        if (!permitted) return null
        return if (next == RecoveryAction.CHECK) copy(action = next, serial = serial + 1,
            check = RecoveryCheck.CHECKING, scope = emptyList(), checkUntilElapsed = null)
        else copy(phase = RecoveryPhase.REQUESTING, serial = serial + 1, action = next,
            expires = null, check = RecoveryCheck.NOT_CHECKED, scope = emptyList(), checkUntilElapsed = null)
    }

    fun matches(ticket: Long, kind: RecoveryAction) = serial == ticket && action == kind

    /** Called only with the existing protocol-verified awaitingOldDevice receipt. */
    fun awaiting(ticket: Long, receipt: ReplacementReceipt, now: Instant): ProductRecoveryFlow {
        if (!matches(ticket, RecoveryAction.NEW)) return this
        return if (now.isBefore(receipt.expires)) copy(phase = RecoveryPhase.AWAITING_OLD,
            action = null, expires = receipt.expires)
        else copy(phase = RecoveryPhase.EXPIRED, action = null, expires = null)
    }

    /** Called only after the old client verified the replaced receipt. */
    fun replaced(ticket: Long) = if (matches(ticket, RecoveryAction.OLD))
        copy(phase = RecoveryPhase.REPLACED, action = null) else this

    /** The returned lease must be from this specific manual read, never a cached proof. */
    fun checked(ticket: Long, proof: ProductAuthorityLease?, elapsed: Long): ProductRecoveryFlow {
        if (!matches(ticket, RecoveryAction.CHECK)) return this
        return if (proof == null || !proof.valid(elapsed)) copy(action = null, check = RecoveryCheck.UNVERIFIED,
            scope = emptyList(), checkUntilElapsed = null)
        else copy(action = null, check = RecoveryCheck.VERIFIED,
            scope = verifiedScope(proof), checkUntilElapsed = proof.deadlineElapsedMs)
    }

    fun forgetCheck() = if (check == RecoveryCheck.VERIFIED)
        copy(check = RecoveryCheck.EXPIRED, scope = emptyList(), checkUntilElapsed = null) else this

    fun received(ticket: Long, reply: RecoveryReply): ProductRecoveryFlow {
        if (serial != ticket) return this
        val confirmed = when (action) {
            RecoveryAction.REDEEM -> if (reply.outcome == "recovered" && reply.successor != null) RecoveryPhase.RECOVERED else null
            RecoveryAction.REISSUE -> if (reply.outcome == "reissued" && reply.successor != null) RecoveryPhase.REISSUED else null
            RecoveryAction.CONFIRM -> if (reply.outcome == "saved" && reply.successor == null) RecoveryPhase.SAVED else null
            else -> return this
        }
        return copy(action = null, phase = confirmed ?: RecoveryPhase.UNCONFIRMED)
    }

    fun failed(ticket: Long): ProductRecoveryFlow = if (ticket != serial || action == null) this
        else if (action == RecoveryAction.CHECK) copy(action = null, check = RecoveryCheck.UNVERIFIED,
            scope = emptyList(), checkUntilElapsed = null)
        else copy(action = null, phase = RecoveryPhase.UNCONFIRMED)

    fun stopWaiting() = copy(serial = serial + 1, action = null, phase = RecoveryPhase.STOPPED,
        expires = null, check = RecoveryCheck.NOT_CHECKED, scope = emptyList(), checkUntilElapsed = null)

    fun tick(now: Instant, elapsed: Long): ProductRecoveryFlow {
        val next = if (expires != null && !now.isBefore(expires))
            copy(phase = RecoveryPhase.EXPIRED, expires = null) else this
        return if (next.checkUntilElapsed != null && (elapsed < 0 || elapsed >= next.checkUntilElapsed))
            next.forgetCheck() else next
    }

    private fun verifiedScope(proof: ProductAuthorityLease): List<String> = buildList {
        for (capability in P2Capability.entries) {
            if (proof.capabilities.has(capability)) add(capability.wire)
        }
        val grants = proof.grants
        if (grants.maintenance) add("maintenance.authorized")
        if (grants.feed) add("subscription.stageRefresh")
        if (grants.credential) add("credential.stage")
        if (grants.strictPreview) add(PRODUCT_STRICT_PREVIEW_ACTION)
        if (grants.strictCatalog) add(PRODUCT_STRICT_CATALOG_ACTION)
        if (grants.strictWrite) add(PRODUCT_STRICT_WRITE_CAPABILITY)
        if (proof.diagnostic != null) add(PRODUCT_FIXED_DIAGNOSTIC_SUBPROTOCOL)
    }
}
