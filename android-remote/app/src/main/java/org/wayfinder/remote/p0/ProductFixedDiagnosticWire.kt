package org.wayfinder.remote.p0

import java.time.Instant
import org.json.JSONObject

/** Only fixed typed messages; the already authenticated channel is provided by the caller. */
internal object ProductFixedDiagnosticWire {
    private val safeRequest = Regex("[A-Za-z0-9_-]{16,64}")

    fun request(start: Boolean, scope: ProductActiveProbeScope, originalId: String): String? {
        if (!scope.valid() || !safeRequest.matches(originalId)) return null
        return JSONObject().put("action", if (start) "probe.start" else "probe.status")
            .put("requestId", originalId).put("targetId", scope.targetId).toString()
    }

    fun receipt(raw: String, scope: ProductActiveProbeScope, originalId: String, now: Instant): FixedDiagnosticReply? {
        if (raw.length !in 1..1024 || !scope.valid() || !safeRequest.matches(originalId)) return null
        val j = runCatching { JSONObject(raw) }.getOrNull() ?: return null
        if (j.opt("targetId") != scope.targetId || j.opt("requestId") != originalId ||
            j.opt("state") != "observed" ||
            j.keys().asSequence().toSet() != setOf("targetId", "requestId", "state", "delayMs", "observedAt")) return null
        val delay = j.opt("delayMs") as? Int ?: return null
        val text = j.opt("observedAt") as? String ?: return null
        val canonical = JSONObject().put("targetId", scope.targetId).put("requestId", originalId)
            .put("state", "observed").put("delayMs", delay).put("observedAt", text).toString()
        if (canonical != raw || !text.matches(Regex("[0-9]{4}-[0-9T:.Z-]+"))) return null
        val at = runCatching { Instant.parse(text) }.getOrNull() ?: return null
        if (delay !in 1..1500 || at.isAfter(now) || !now.isBefore(at.plusSeconds(120))) return null
        return FixedDiagnosticReply(scope, originalId, delay, at)
    }
}

/** The exact wire call used by product entry; the reviewed transport owner injects a session. */
internal class ProductFixedDiagnosticContractEndpoint(
    private val exchange: (String, (String) -> Unit) -> AutoCloseable,
    private val now: () -> Instant,
) : FixedDiagnosticEndpoint {
    override fun start(scope: ProductActiveProbeScope, requestId: String, onReply: (FixedDiagnosticReply) -> Unit): AutoCloseable =
        exchange(requireNotNull(ProductFixedDiagnosticWire.request(true, scope, requestId))) {
            ProductFixedDiagnosticWire.receipt(it, scope, requestId, now())?.let(onReply)
        }

    fun status(scope: ProductActiveProbeScope, originalId: String, onReply: (FixedDiagnosticReply?) -> Unit): AutoCloseable =
        exchange(requireNotNull(ProductFixedDiagnosticWire.request(false, scope, originalId))) {
            onReply(ProductFixedDiagnosticWire.receipt(it, scope, originalId, now()))
        }
}