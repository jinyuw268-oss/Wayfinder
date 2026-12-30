package org.wayfinder.remote.p0

import java.time.Instant
import java.util.concurrent.CompletableFuture

internal enum class FactorSubmission { ACCEPTED, FORMAT_REJECTED, INACTIVE }

/** Calls the original receiver once and consumes its actual Boolean; no authentication rule is changed. */
internal fun receiveRecoveryFactor(
    reviewed: FactorPrompt, current: FactorPrompt?, waiter: CompletableFuture<String>?,
    foreground: Boolean, now: Instant, assertion: String,
): FactorSubmission {
    if (submitIndependentFactor(reviewed, current, waiter, foreground, now, assertion)) return FactorSubmission.ACCEPTED
    return if (foreground && reviewed === current && waiter != null && !waiter.isDone && now.isBefore(reviewed.until))
        FactorSubmission.FORMAT_REJECTED else FactorSubmission.INACTIVE
}

/** The Compose button directly uses this event handler. It contains no proof or challenge material. */
internal data class RecoveryFactorForm(
    val active: Boolean = true,
    val accepted: Boolean = false,
    val formatError: Boolean = false,
) {
    fun edit() = if (active) copy(formatError = false) else this
    fun submit(assertion: String, send: (String) -> FactorSubmission): RecoveryFactorForm {
        if (!active) return this
        return when (send(assertion)) {
            FactorSubmission.ACCEPTED -> RecoveryFactorForm(active = false, accepted = true)
            FactorSubmission.FORMAT_REJECTED -> copy(formatError = true)
            FactorSubmission.INACTIVE -> stop()
        }
    }
    fun stop() = RecoveryFactorForm(active = false)
    fun at(now: Instant, until: Instant) = if (now.isBefore(until)) this else stop()
}

internal enum class RecoveryScope {
    SNAPSHOT, OVERVIEW, HEALTH, POLICY, NODES, TERMINALS, SUBSCRIPTIONS, EVENTS,
    MAINTENANCE, REFRESH_SUBSCRIPTIONS, STAGE_CREDENTIAL, PREVIEW_EXIT, EXIT_CHOICES, APPROVED_EXIT_WRITE, FIXED_DIAGNOSTIC,
}

private fun recoveryScope(proof: ProductAuthorityLease): List<RecoveryScope> = buildList {
    val labels = mapOf(P2Capability.P0_SNAPSHOT to RecoveryScope.SNAPSHOT,
        P2Capability.OVERVIEW to RecoveryScope.OVERVIEW, P2Capability.HEALTH to RecoveryScope.HEALTH,
        P2Capability.POLICY to RecoveryScope.POLICY,
        P2Capability.PROXIES to RecoveryScope.NODES, P2Capability.STRICT to RecoveryScope.TERMINALS,
        P2Capability.SUBSCRIPTIONS to RecoveryScope.SUBSCRIPTIONS, P2Capability.EVENTS to RecoveryScope.EVENTS)
    for ((capability, label) in labels) if (proof.capabilities.has(capability)) add(label)
    val grants = proof.grants
    if (grants.maintenance) add(RecoveryScope.MAINTENANCE)
    if (grants.feed) add(RecoveryScope.REFRESH_SUBSCRIPTIONS)
    if (grants.credential) add(RecoveryScope.STAGE_CREDENTIAL)
    if (grants.strictPreview) add(RecoveryScope.PREVIEW_EXIT)
    if (grants.strictCatalog) add(RecoveryScope.EXIT_CHOICES)
    if (grants.strictWrite) add(RecoveryScope.APPROVED_EXIT_WRITE)
    if (proof.diagnostic != null) add(RecoveryScope.FIXED_DIAGNOSTIC)
}

/** Only this projection reaches the authorized page; no proof or session data is displayed. */
internal data class RecoveryAuthorityProjection(val scope: List<RecoveryScope>)

internal class RecoveryAuthorityNotice(
    private val proof: ProductAuthorityLease,
    private val sessionIdentity: Any,
) {
    fun project(currentProof: ProductAuthorityLease?, currentSessionIdentity: Any?, entry: ProductEntry,
        elapsed: Long, foreground: Boolean): RecoveryAuthorityProjection? {
        if (!foreground || entry != ProductEntry.AUTHORIZED || currentProof !== proof ||
            currentSessionIdentity !== sessionIdentity || !proof.valid(elapsed)) return null
        return RecoveryAuthorityProjection(recoveryScope(proof))
    }
    override fun toString() = "[current manual authorization presentation]"
}

/** Activity-level result is independent of the sensitive form's disposable lifetime.
 * No recovery code, comparison code, challenge, assertion or receipt is kept here. */
internal data class ProductRecoveryPresentation(
    val flow: ProductRecoveryFlow = ProductRecoveryFlow(),
    val notice: RecoveryAuthorityNotice? = null,
) {
    fun beginManualCheck(): ProductRecoveryPresentation? =
        flow.start(RecoveryAction.CHECK)?.let { ProductRecoveryPresentation(it) }

    fun manualResult(ticket: Long, proof: ProductAuthorityLease?, sessionIdentity: Any,
        elapsed: Long): ProductRecoveryPresentation {
        if (!flow.matches(ticket, RecoveryAction.CHECK)) return this
        val next = flow.checked(ticket, proof, elapsed)
        return ProductRecoveryPresentation(next,
            if (proof != null && next.check == RecoveryCheck.VERIFIED) RecoveryAuthorityNotice(proof, sessionIdentity) else null)
    }
    fun leaveForm() = copy(flow = flow.clear())
    fun closeNotice() = copy(notice = null)
    fun authorityChanged() = ProductRecoveryPresentation(flow.forgetCheck())
    fun leaveAll() = ProductRecoveryPresentation(flow.clear())
}
