package org.wayfinder.remote.p0

import java.time.Duration
import java.time.Instant

/**
 * UI-only evidence from the authenticated product read handshake.
 * It is never persisted or accepted as permission to send a command.
 */
internal class ProductAuthorityLease private constructor(
    deadline: Long,
    val grants: ProductGrants,
    val capabilities: P2Capabilities,
    val diagnostic: IntegratedDiagnosticOffer?,
) {
    @Volatile var deadlineElapsedMs = deadline
        private set

    fun valid(elapsedMs: Long) = elapsedMs in 0 until deadlineElapsedMs

    /** Takes over the deadline of a newer proof with the same grants, so work started here stays bound. */
    fun extend(renewed: ProductAuthorityLease) { deadlineElapsedMs = renewed.deadlineElapsedMs }

    companion object {
        private const val MAX_PRESENTATION_MS = 60_000L

        fun verified(
            expiresAt: Instant, now: Instant, elapsedMs: Long, grants: ProductGrants,
            capabilities: P2Capabilities = P2Capabilities.from(1, 1, emptyList()),
            diagnostic: IntegratedDiagnosticOffer? = null,
        ): ProductAuthorityLease {
            require(expiresAt.isAfter(now) && elapsedMs >= 0 && elapsedMs < Long.MAX_VALUE - MAX_PRESENTATION_MS)
            val timeout = Duration.between(now, minOf(now.plusMillis(MAX_PRESENTATION_MS), expiresAt)).toMillis()
            require(timeout > 0)
            return ProductAuthorityLease(elapsedMs + timeout, grants, capabilities,diagnostic)
        }
    }
}

internal enum class ProductEntry { WELCOME, PENDING_APPROVAL, NEEDS_SIGN_IN, VERIFY_DEVICE, AUTHORIZED }

internal fun productEntry(
    hasBinding: Boolean,
    hasIdentitySession: Boolean,
    pairingPending: Boolean,
    proof: ProductAuthorityLease?,
    nowElapsedMs: Long,
    signInRequired: Boolean = false,
): ProductEntry = when {
    hasIdentitySession && proof?.valid(nowElapsedMs) == true -> ProductEntry.AUTHORIZED
    hasIdentitySession && signInRequired -> ProductEntry.NEEDS_SIGN_IN
    hasIdentitySession && pairingPending -> ProductEntry.PENDING_APPROVAL
    hasIdentitySession -> ProductEntry.VERIFY_DEVICE
    hasBinding -> ProductEntry.NEEDS_SIGN_IN
    else -> ProductEntry.WELCOME
}
