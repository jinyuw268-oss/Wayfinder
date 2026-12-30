package org.wayfinder.remote.p0

import java.time.Instant

/**
 * Call-side bridge for an already verified owner-fixed diagnostic capability.
 * Implementations are main-thread, one-shot, and may only accept the opaque scope, never a URL.
 * The baseline supplies no production implementation: absence must stay unavailable.
 */
internal fun interface FixedDiagnosticEndpoint {
    fun start(scope: ProductActiveProbeScope, requestId: String, onReply: (FixedDiagnosticReply) -> Unit): AutoCloseable
}

internal data class FixedDiagnosticReply(
    val authenticatedScope: ProductActiveProbeScope,
    val originalRequestId: String,
    val delayMs: Int?,
    val observedAt: Instant?,
)

internal class ProductFixedDiagnosticEntry(
    private val endpoint: FixedDiagnosticEndpoint?,
    private val currentGrant: () -> FixedDiagnosticGrant?,
    private val elapsed: () -> Long,
    private val wall: () -> Instant,
    private val requestId: () -> String,
) {
    private val lifecycle = FixedDiagnosticLifecycle()
    private var dispatch: FixedDiagnosticLifecycle.Run? = null
    private var handle: AutoCloseable? = null
    private var lastId: String? = null

    fun presenceGrant(): FixedDiagnosticGrant? = currentGrant()?.takeIf {
        endpoint != null && it.canStart && it.scope.valid() && elapsed() in 0 until it.validUntilElapsed
    }

    fun runAfterPresenceFor(expected: FixedDiagnosticGrant, verified: Boolean): Boolean {
        if (!verified || presenceGrant() != expected) return false
        return runAfterPresence(true)
    }

    /** Called only by the product click/presence completion, never by observing the screen. */
    fun runAfterPresence(presenceVerified: Boolean): Boolean {
        val source = endpoint ?: return false
        val run = lifecycle.begin(currentGrant(), presenceVerified, elapsed(), wall()) ?: return false
        val id = requestId()
        if (!Regex("[A-Za-z0-9_-]{16,64}").matches(id) || lastId == id) {
            lifecycle.cancel(run)
            return false
        }
        lastId = id
        dispatch = run
        val cancel = try {
            source.start(run.scope, id) { reply ->
                if (dispatch !== run || reply.authenticatedScope != run.scope || reply.originalRequestId != id) return@start
                lifecycle.complete(run, reply.delayMs?.takeIf { it in 1..1500 }, reply.observedAt,
                    currentGrant(), elapsed(), wall())
                finish(run)
            }
        } catch (_: Exception) {
            lifecycle.cancel(run)
            finish(run)
            return false
        }
        if (dispatch === run) handle = cancel else closeQuietly(cancel)
        return true
    }

    /** Physical/offline UI may poll only local state, never initiate a request. */
    fun view(): FixedDiagnosticView {
        val view = lifecycle.view(currentGrant().takeIf { endpoint != null }, elapsed(), wall())
        if (view.phase != FixedDiagnosticPhase.WAITING) dispatch?.let(::finish)
        return view
    }

    fun cancelWaiting() {
        dispatch?.let {
            lifecycle.cancel(it)
            finish(it)
        }
    }

    private fun finish(run: FixedDiagnosticLifecycle.Run) {
        if (dispatch !== run) return
        dispatch = null
        val saved = handle
        handle = null
        saved?.let(::closeQuietly)
    }

    private fun closeQuietly(owned: AutoCloseable) {
        try { owned.close() } catch (_: Exception) { /* No receipt or UI text derived from close. */ }
    }
}