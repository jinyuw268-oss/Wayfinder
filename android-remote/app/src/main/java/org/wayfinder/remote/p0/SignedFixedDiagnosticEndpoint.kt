package org.wayfinder.remote.p0

import android.app.Activity
import android.os.CancellationSignal
import java.time.Instant
import org.json.JSONObject

/** Requires an authenticated owner channel. An unauthenticated start is forbidden. */
internal class SignedFixedDiagnosticEndpoint(
    private val activity: Activity,
    private val currentBinding: () -> DiagnosticPresenceBinding?,
    private val exchange: (String, (String) -> Unit) -> AutoCloseable,
    private val now: () -> Instant,
    private val elapsed: () -> Long,
) : FixedDiagnosticEndpoint {
    override fun start(scope: ProductActiveProbeScope, requestId: String, onReply: (FixedDiagnosticReply) -> Unit): AutoCloseable {
        val b = currentBinding()?.takeIf { it.usable() && it.scope == scope } ?: return AutoCloseable {}
        require(requestId.matches(Regex("[A-Za-z0-9_-]{16,64}")))
        val signal = CancellationSignal()
        val handles = mutableListOf<AutoCloseable>()
        var closed = false
        var prepared = false
        var submitted = false
        fun close(item: AutoCloseable) { runCatching { item.close() } }
        fun retain(item: AutoCloseable) { if (closed) close(item) else handles.add(item) }
        fun finish() {
            if (!closed) {
                closed = true
                signal.cancel()
                handles.toList().forEach(::close)
                handles.clear()
            }
        }
        fun failed() {
            if (!closed && currentBinding() == b) onReply(FixedDiagnosticReply(scope,requestId,null,null))
            finish()
        }
        val prepare = JSONObject().put("action","probe.prepare").put("requestId",requestId).put("targetId",scope.targetId)
        try { retain(exchange(prepare.toString()) receive@{ raw ->
            if (closed || prepared || currentBinding() != b) return@receive
            prepared = true
            val p = parseOffer(raw,b,requestId,now(),elapsed()) ?: run { failed();return@receive }
            val opened = FixedDiagnosticHardwareConfirmation.sign(activity,b,signal,
              { if (closed) null else p.take(currentBinding(),now(),elapsed()) }) signed@{ proof ->
                if (closed || submitted || !p.current(currentBinding(),now(),elapsed())) { finish();return@signed }
                if (proof == null || canonicalBase64(proof,104) == null) {failed();return@signed}
                submitted = true
                val start = JSONObject().put("action","probe.start").put("requestId",requestId)
                    .put("targetId",scope.targetId).put("signature",proof)
                try {
                    retain(exchange(start.toString()) result@{ reply ->
                        if (closed || currentBinding() != b) return@result
                        val observation = ProductFixedDiagnosticWire.receipt(reply,scope,requestId,now())
                        if (observation != null) onReply(observation) else failed()
                        finish()
                    })
                } catch (_: Exception) { failed() }
            }
            if (!opened) failed()
        }) } catch (_: Exception) { failed() }
        return AutoCloseable { finish() }
    }

    companion object {
        fun parseOffer(raw: String, binding: DiagnosticPresenceBinding, requestId: String,
                       now: Instant, elapsed: Long): DiagnosticPreparedProof? {
            if (raw.length !in 1..1500) return null
            val j = runCatching { JSONObject(raw) }.getOrNull() ?: return null
            val bytes = j.opt("signingBytes") as? String ?: return null
            val expires = j.opt("expiresAt") as? String ?: return null
            val wanted = JSONObject().put("state","confirmation_required").put("requestId",requestId)
                .put("targetId",binding.scope.targetId).put("signingBytes",bytes).put("expiresAt",expires).toString()
            if (raw != wanted) return null // the typed Go struct emits this order; reject duplicate/extra input
            val at = runCatching { Instant.parse(expires) }.getOrNull() ?: return null
            return DiagnosticPreparedProof.parse(bytes,at,binding,requestId,now,elapsed)
        }
    }
}
