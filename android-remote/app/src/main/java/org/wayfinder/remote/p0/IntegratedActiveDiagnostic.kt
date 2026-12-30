package org.wayfinder.remote.p0

import java.time.Instant

internal const val PRODUCT_FIXED_DIAGNOSTIC_SUBPROTOCOL = "wayfinder-fixed-diagnostic-v1"

internal data class IntegratedDiagnosticOffer(
    val node: String, val target: String, val generation: ULong, val revision: Long,
    val device: String, val principal: String, val router: String, val presentationSession: String,
) {
    fun wireTag() = "diag.fixed.v1:$node:$target:$generation:$revision"
    fun scope() = ProductActiveProbeScope(router, principal, device, generation, revision, target)
    fun grant(deadline: Long) = ActiveDiagnosticUiGrant(presentationSession,generation,node,target,deadline)
    companion object {
        private val opaque = Regex("[A-Za-z0-9_-]{1,64}")
        private val ref = Regex("[A-Za-z0-9_-]{16,128}")
        fun from(names: List<String>, ch: Challenge): IntegratedDiagnosticOffer? =
            parse(names,ch.routerId,ch.deviceId,ch.identityHash,ch.sessionId)
        fun parse(names: List<String>, router: String, device: String, principal: String, session: String): IntegratedDiagnosticOffer? {
            val entry=names.filter{it.startsWith("diag.fixed.v1:")}.singleOrNull() ?: return null
            val parts=entry.split(':')
            if(parts.size!=5 || !opaque.matches(parts[1]) || !opaque.matches(parts[2]) || !ref.matches(session))return null
            val g=parts[3].toULongOrNull() ?: return null
            val r=parts[4].toLongOrNull() ?: return null
            if(g.toString()!=parts[3] || r.toString()!=parts[4])return null
            val o=IntegratedDiagnosticOffer(parts[1],parts[2],g,r,device,principal,router,session)
            return o.takeIf{it.scope().valid()}
        }
    }
}

/** Real node action adapter: it has no access to a URL, alternate route or retry. */
internal class IntegratedActiveDiagnosticService(
    private val offer: IntegratedDiagnosticOffer,
    private val latest: () -> ActiveDiagnosticUiGrant?,
    private val clock: () -> Long,
    private val wall: () -> Instant,
    private val oneExchange: suspend (IntegratedDiagnosticOffer, String) -> FixedDiagnosticReply?,
) : ActiveDiagnosticUiService {
    override suspend fun measureOnce(request: ActiveDiagnosticUiRequest): ActiveDiagnosticUiReply {
        fun current() = request.grant.sameScope(latest()) &&
            request.grant == offer.grant(request.grant.deadlineElapsedMs) &&
            request.grant.current(offer.node,clock())
        if(!current() || !request.attemptId.matches(Regex("[A-Za-z0-9_-]{16,64}")))return ActiveDiagnosticUiReply.Rejected
        val answer=oneExchange(offer,request.attemptId) ?: return ActiveDiagnosticUiReply.Failed
        if(!current() || answer.authenticatedScope!=offer.scope() ||
            answer.originalRequestId!=request.attemptId)return ActiveDiagnosticUiReply.Rejected
        val at=answer.observedAt ?: return ActiveDiagnosticUiReply.Failed
        val delay=answer.delayMs ?: return ActiveDiagnosticUiReply.Failed
        val now=wall()
        if(delay !in 1..1500 || at.isAfter(now) || !now.isBefore(at.plusSeconds(120)))return ActiveDiagnosticUiReply.Failed
        return ActiveDiagnosticUiReply.Observed(request,at,delay)
    }
}
