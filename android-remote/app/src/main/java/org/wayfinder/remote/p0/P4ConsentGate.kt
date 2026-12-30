package org.wayfinder.remote.p0

import java.time.Instant
import java.util.concurrent.CompletableFuture

/** The values the old phone confirms for one replacement request. */
internal data class ReplacementApproval(val operation:String,val newDevice:String,val code:String) {
    override fun toString()="[private local replacement approval]"
}

/**
 * Foreground-only exact consent. No persistent state, network authority or proof is stored here.
 * All form edits invalidate the ticket, even an edit followed by restoring the old value.
 */
internal fun validReplacementOperationId(value: String) = value.length in 24..64 && privateObjectId.matches(value)

internal class P4ConsentGate {
    internal sealed class Ticket {
        class Swap(val approval: ReplacementApproval) : Ticket()
        class Recover(val alias: String, val mode: RecoveryFactorMode) : Ticket()
        final override fun toString() = "[private one-use review]"
    }
    private var current: Ticket? = null

    fun invalidate() { current = null }
    fun swap(operation: String, device: String, comparison: String): Ticket.Swap? {
        invalidate()
        if (!validReplacementOperationId(operation) || !fullDeviceId.matches(device) || !shorterProof.matches(comparison)) return null
        return Ticket.Swap(ReplacementApproval(operation, device, comparison)).also { current = it }
    }
    fun recovery(alias: String, hasValidOfflineCode: Boolean, mode: RecoveryFactorMode): Ticket.Recover? {
        invalidate()
        if (!validDeviceAlias(alias) || !hasValidOfflineCode) return null
        return Ticket.Recover(alias, mode).also { current = it }
    }
    fun take(ticket: Ticket, busy: Boolean): Boolean {
        if (current !== ticket || busy) return false
        invalidate()
        return true
    }
}

/** The UI callback must match the exact current prompt, not just the currently installed future. */
internal fun submitIndependentFactor(
    reviewed: FactorPrompt, current: FactorPrompt?, waiter: CompletableFuture<String>?,
    foreground: Boolean, now: Instant, assertion: String,
): Boolean {
    if (!foreground || reviewed !== current || waiter == null || waiter.isDone) return false
    if (!now.isBefore(reviewed.until)) {
        waiter.completeExceptionally(P4FactorExpired())
        return false
    }
    if (assertion.length !in 16..4096 || assertion.any { it.isISOControl() } ||
        (reviewed.webKeyOrigin != null) != assertion.startsWith("wf-webauthn1.")) return false
    return waiter.complete(assertion)
}

internal fun cancelIndependentFactor(reviewed: FactorPrompt, current: FactorPrompt?, waiter: CompletableFuture<String>?) =
    reviewed === current && waiter?.cancel(false) == true

internal class P4FactorExpired : Exception()

/** Waiting for the private factor happens before sending the recovery request. */
internal fun awaitIndependentProof(
    prompt: FactorPrompt, waiter: CompletableFuture<String>, now: Instant,
): String {
    val millis = java.time.Duration.between(now, prompt.until).toMillis().coerceAtMost(43000)
    try {
        if (millis <= 0) throw P4FactorExpired()
        return waiter.get(millis,java.util.concurrent.TimeUnit.MILLISECONDS)
    } catch (_: java.util.concurrent.CancellationException) {
        throw LoginFailure(FailureLabel.RECOVERY_CANCELED)
    } catch (_: java.util.concurrent.TimeoutException) {
        throw LoginFailure(FailureLabel.RECOVERY_EXPIRED)
    } catch (_: P4FactorExpired) {
        throw LoginFailure(FailureLabel.RECOVERY_EXPIRED)
    } catch (e: java.util.concurrent.ExecutionException) {
        if (e.cause !is P4FactorExpired) throw e
        throw LoginFailure(FailureLabel.RECOVERY_EXPIRED)
    } finally {
        // A late callback must not feed the old waiter even before the UI cleanup runs.
        waiter.cancel(false)
    }
}
