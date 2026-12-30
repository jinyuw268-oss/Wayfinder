package org.wayfinder.remote.p0

import java.time.Instant

private val probeObject = Regex("[A-Za-z0-9_-]{1,64}")
private val probeDigest = Regex("[0-9a-f]{64}")

/** Exact opaque scope reused from the fixed diagnostic protocol. */
internal data class ProductActiveProbeScope(
    val routerId: String,
    val principalDigest: String,
    val deviceId: String,
    val generation: ULong,
    val profileRevision: Long,
    val targetId: String,
) {
    internal fun valid() = probeObject.matches(routerId) && probeDigest.matches(principalDigest) &&
        probeDigest.matches(deviceId) && generation > 0uL && profileRevision > 0 && probeObject.matches(targetId)

    override fun toString() = "[private fixed diagnostic scope]"
}

/** An explicit, authenticated fixed-diagnostic grant; HEALTH/catalog is not such a grant. */
internal data class FixedDiagnosticGrant(
    val scope: ProductActiveProbeScope,
    val validUntilElapsed: Long,
    val canStart: Boolean,
)

internal enum class FixedDiagnosticPhase { UNAVAILABLE, READY, WAITING, CANCELLED, TIMED_OUT, NOT_OBSERVED, OBSERVED }
internal data class FixedDiagnosticView(
    val phase: FixedDiagnosticPhase, val delayMs: Int? = null, val sampledAt: Instant? = null,
)

/** Main-thread owner; never negotiates authority, accepts a destination or creates a transport. */
internal class FixedDiagnosticLifecycle {
    internal class Run internal constructor(
        val scope: ProductActiveProbeScope, val beganElapsed: Long, val beganWall: Instant,
    )

    private data class Observation(val value: Int, val at: Instant, val acceptedElapsed: Long)
    private var scope: ProductActiveProbeScope? = null
    private var active: Run? = null
    private var display: Observation? = null
    private var phase = FixedDiagnosticPhase.UNAVAILABLE

    private fun reconcile(grant: FixedDiagnosticGrant?, elapsed: Long, wall: Instant): Boolean {
        val g = grant?.takeIf { elapsed >= 0 && elapsed < it.validUntilElapsed && it.scope.valid() && it.canStart }
        if (g == null || g.scope != scope) {
            active = null
            display = null
            scope = g?.scope
            phase = if (g == null) FixedDiagnosticPhase.UNAVAILABLE else FixedDiagnosticPhase.READY
            return g != null
        }
        active?.let {
            if (elapsed < it.beganElapsed || elapsed - it.beganElapsed >= WAIT_MS || wall.isBefore(it.beganWall)) {
                active = null
                phase = FixedDiagnosticPhase.TIMED_OUT
            }
        }
        display?.let {
            if (wall.isBefore(it.at) || !wall.isBefore(it.at.plusMillis(FRESH_MS)) ||
                elapsed < it.acceptedElapsed || elapsed - it.acceptedElapsed >= FRESH_MS) {
                display = null
                phase = FixedDiagnosticPhase.NOT_OBSERVED
            }
        }
        return true
    }

    /** Never call for a timer, page entry or network transition. Presence is verified by the host. */
    fun begin(grant: FixedDiagnosticGrant?, foregroundUserPresenceConfirmed: Boolean, elapsed: Long, wall: Instant): Run? {
        if (!reconcile(grant, elapsed, wall) || !foregroundUserPresenceConfirmed || active != null) return null
        val g = requireNotNull(grant)
        display = null
        phase = FixedDiagnosticPhase.WAITING
        return Run(g.scope, elapsed, wall).also { active = it }
    }

    /** Cancellation ends local waiting; a remote effect is not inferred either way. */
    fun cancel(run: Run) {
        if (active !== run) return
        active = null
        display = null
        phase = FixedDiagnosticPhase.CANCELLED
    }

    /** Accept only a provider-verified exact receipt for this in-memory attempt. */
    fun complete(
        run: Run, verifiedDelayMs: Int?, observedAt: Instant?, grant: FixedDiagnosticGrant?, elapsed: Long, wall: Instant,
    ) {
        if (!reconcile(grant, elapsed, wall) || active !== run) return
        active = null
        if (verifiedDelayMs == null || verifiedDelayMs !in 0..30_000 || observedAt == null ||
            observedAt.isBefore(run.beganWall) || observedAt.isAfter(wall) || !wall.isBefore(observedAt.plusMillis(FRESH_MS))) {
            phase = FixedDiagnosticPhase.NOT_OBSERVED
            return
        }
        phase = FixedDiagnosticPhase.OBSERVED
        display = Observation(verifiedDelayMs, observedAt, elapsed)
    }

    fun view(grant: FixedDiagnosticGrant?, elapsed: Long, wall: Instant): FixedDiagnosticView {
        reconcile(grant, elapsed, wall)
        return FixedDiagnosticView(phase, display?.value, display?.at)
    }

    private companion object {
        const val WAIT_MS = 15_000L
        const val FRESH_MS = 120_000L
    }
}
