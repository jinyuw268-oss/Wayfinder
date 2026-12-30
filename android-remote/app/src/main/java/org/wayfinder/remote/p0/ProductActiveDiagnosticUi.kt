package org.wayfinder.remote.p0

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withTimeoutOrNull
import java.time.Instant
import java.util.UUID

private val diagnosticObjectId = Regex("[A-Za-z0-9_-]{1,64}")
private val diagnosticSessionId = Regex("[A-Za-z0-9_-]{16,128}")

/** Only a verified owner session adapter supplies this dedicated grant.
 * The sessionRef is opaque and is never an Access or bearer token. */
internal data class ActiveDiagnosticUiGrant(
    val sessionRef: String,
    val deviceGeneration: ULong,
    val nodeId: String,
    val approvedTargetId: String,
    val deadlineElapsedMs: Long,
) {
    fun current(selectedNodeId: String, elapsedMs: Long): Boolean =
        elapsedMs >= 0 && deadlineElapsedMs > elapsedMs && deviceGeneration > 0uL &&
            nodeId == selectedNodeId && diagnosticObjectId.matches(nodeId) &&
            diagnosticObjectId.matches(approvedTargetId) && diagnosticSessionId.matches(sessionRef)

    /** A renewed deadline alone does not change what the grant allows. */
    fun sameScope(other: ActiveDiagnosticUiGrant?) =
        other != null && copy(deadlineElapsedMs = other.deadlineElapsedMs) == other
    override fun toString() = "[private diagnostic grant]"
}

internal data class ActiveDiagnosticUiRequest(
    val attemptId: String,
    val grant: ActiveDiagnosticUiGrant,
) {
    override fun toString() = "[private diagnostic request]"
}

internal sealed interface ActiveDiagnosticUiReply {
    data class Observed(
        val request: ActiveDiagnosticUiRequest,
        val observedAt: Instant,
        val delayMs: Int,
    ) : ActiveDiagnosticUiReply

    data object Rejected : ActiveDiagnosticUiReply
    data object Failed : ActiveDiagnosticUiReply
}

/** Injected service. A4 has no live provider, network code, or hardware requirement. */
internal fun interface ActiveDiagnosticUiService {
    suspend fun measureOnce(request: ActiveDiagnosticUiRequest): ActiveDiagnosticUiReply
}

internal data class ActiveDiagnosticUiBinding(
    val grant: () -> ActiveDiagnosticUiGrant?,
    val service: ActiveDiagnosticUiService,
    val nodeAlias: String?,
) {
    constructor(grant: () -> ActiveDiagnosticUiGrant?, service: ActiveDiagnosticUiService) : this(grant, service, null)

    /** Only the existing public detail alias is a display value, never a grant or target identifier. */
    fun forSelectedRow(row: P2Row): ActiveDiagnosticUiBinding? {
        val exact = grant() ?: return null
        if (row.id != exact.nodeId) return null
        val alias = row.alias.takeUnless { it.isBlank() || it == exact.nodeId ||
            it.contains(exact.approvedTargetId, ignoreCase = true) || it.contains(exact.sessionRef, ignoreCase = true) }
        return copy(nodeAlias = alias)
    }

    override fun toString() = "[private diagnostic binding]"
}

internal enum class ActiveDiagnosticUiPhase {
    HIDDEN, READY, WAITING, CANCELLED, TIMED_OUT, EXPIRED, REJECTED, FAILED, OBSERVED,
}

internal data class ActiveDiagnosticUiView(
    val phase: ActiveDiagnosticUiPhase,
    val result: ProductDiagnosticResult? = null,
) {
    val delayMs: Int? get() = result?.delayMs
}

/** Main-thread, per-route controller. Merely rendering or refreshing the page never measures. */
internal class ActiveDiagnosticUiController(
    private val binding: ActiveDiagnosticUiBinding,
    private val nodeId: String,
    private val elapsedMs: () -> Long,
    private val wall: () -> Instant,
    private val requestId: () -> String = { UUID.randomUUID().toString() },
    private val waitMs: Long = 15_000,
    private val freshMs: Long = 120_000,
) {
    private data class Pending(
        val request: ActiveDiagnosticUiRequest,
        val startedElapsedMs: Long,
        val startedAt: Instant,
        var dispatched: Boolean = false,
    )
    private data class Display(val delayMs: Int, val at: Instant, val receivedElapsedMs: Long)

    private var grant: ActiveDiagnosticUiGrant? = null
    private var pending: Pending? = null
    private var display: Display? = null
    private var phase = ActiveDiagnosticUiPhase.HIDDEN

    private fun reconcile(now: Long, at: Instant) {
        val next = binding.grant()?.takeIf { it.current(nodeId, now) }
        if (next != null && next.sameScope(grant)) {
            grant = next
        } else if (grant != next) {
            pending = null
            display = null
            grant = next
            phase = if (next == null) ActiveDiagnosticUiPhase.HIDDEN else ActiveDiagnosticUiPhase.READY
        }
        if (next == null) return
        pending?.let {
            if (now < it.startedElapsedMs || now - it.startedElapsedMs >= waitMs || at.isBefore(it.startedAt)) {
                pending = null
                phase = ActiveDiagnosticUiPhase.TIMED_OUT
            }
        }
        display?.let {
            if (at.isBefore(it.at) || !at.isBefore(it.at.plusMillis(freshMs)) ||
                now < it.receivedElapsedMs || now - it.receivedElapsedMs >= freshMs) {
                display = null
                phase = ActiveDiagnosticUiPhase.EXPIRED
            }
        }
    }

    fun view(): ActiveDiagnosticUiView {
        reconcile(elapsedMs(), wall())
        return ActiveDiagnosticUiView(phase, display?.let { ProductDiagnosticResult(it.delayMs, it.at) })
    }

    /** Only from an explicit foreground click. No hardware attestation required. */
    fun begin(): ActiveDiagnosticUiRequest? {
        val now = elapsedMs()
        val at = wall()
        reconcile(now, at)
        val exact = grant ?: return null
        if (pending != null) return null
        val id = requestId()
        if (!diagnosticSessionId.matches(id)) return null
        val request = ActiveDiagnosticUiRequest(id, exact)
        pending = Pending(request, now, at)
        display = null
        phase = ActiveDiagnosticUiPhase.WAITING
        return request
    }

    suspend fun submit(request: ActiveDiagnosticUiRequest) {
        val now = elapsedMs()
        reconcile(now, wall())
        val run = pending?.takeIf { it.request === request && !it.dispatched } ?: return
        run.dispatched = true
        val reply = try {
            withTimeoutOrNull(waitMs - (now - run.startedElapsedMs)) {
                binding.service.measureOnce(request)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            ActiveDiagnosticUiReply.Failed
        }
        val returnedAt = wall()
        val returnedElapsed = elapsedMs()
        reconcile(returnedElapsed, returnedAt)
        if (pending !== run) return
        pending = null
        phase = when (reply) {
            null -> ActiveDiagnosticUiPhase.TIMED_OUT
            ActiveDiagnosticUiReply.Rejected -> ActiveDiagnosticUiPhase.REJECTED
            ActiveDiagnosticUiReply.Failed -> ActiveDiagnosticUiPhase.FAILED
            is ActiveDiagnosticUiReply.Observed -> {
                if (reply.request != request || reply.observedAt.isBefore(run.startedAt) ||
                    reply.observedAt.isAfter(returnedAt) || !returnedAt.isBefore(reply.observedAt.plusMillis(freshMs)) ||
                    reply.delayMs !in 0..30_000) {
                    ActiveDiagnosticUiPhase.FAILED
                } else {
                    display = Display(reply.delayMs, reply.observedAt, returnedElapsed)
                    ActiveDiagnosticUiPhase.OBSERVED
                }
            }
        }
    }

    /** Stops local waiting; deliberately does not claim remote I/O was canceled. */
    fun cancelWaiting() {
        if (pending == null) return
        pending = null
        display = null
        phase = ActiveDiagnosticUiPhase.CANCELLED
    }

    fun leave() {
        pending = null
        display = null
        grant = null
        phase = ActiveDiagnosticUiPhase.HIDDEN
    }
}
