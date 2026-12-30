package org.wayfinder.remote.p0.ui.v1

import android.app.Activity
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import java.time.Instant
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.DiagnosticPresenceBinding
import org.wayfinder.remote.p0.FixedDiagnosticGrant
import org.wayfinder.remote.p0.FixedDiagnosticPhase
import org.wayfinder.remote.p0.FixedDiagnosticView
import org.wayfinder.remote.p0.ProductFixedDiagnosticEntry
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.SignedFixedDiagnosticEndpoint

internal class FixedDiagnosticBinding private constructor(val entry: ProductFixedDiagnosticEntry) {
    companion object {
        // Only an already-authenticated fixed owner channel can supply an exact grant and key binding.
        fun signed(
            activity: Activity,
            grant: () -> FixedDiagnosticGrant?,
            trustedBinding: () -> DiagnosticPresenceBinding?,
            exchange: (String,(String) -> Unit) -> AutoCloseable,
            elapsed: () -> Long,
            wall: () -> Instant,
            requestId: () -> String,
        ): FixedDiagnosticBinding {
            val endpoint = SignedFixedDiagnosticEndpoint(activity,trustedBinding,exchange,wall,elapsed)
            val guarded = { grant()?.takeIf { trustedBinding()?.let { b -> b.usable() && b.scope == it.scope } == true } }
            return FixedDiagnosticBinding(ProductFixedDiagnosticEntry(endpoint,guarded,elapsed,wall,requestId))
        }
    }
}

@Composable
internal fun WfV1FixedDiagnosticEntry(binding: FixedDiagnosticBinding) {
    val entry = binding.entry
    val foreground = rememberDiagnosticForeground(entry, entry::cancelWaiting)
    val epoch = foreground.epoch
    var view by remember(entry, epoch) { mutableStateOf(FixedDiagnosticView(FixedDiagnosticPhase.UNAVAILABLE)) }
    var shown by remember(entry, epoch) { mutableStateOf<FixedDiagnosticGrant?>(null) }
    fun update() {
        if (!foreground.current(epoch)) return
        view = entry.view()
        shown = entry.presenceGrant()
    }
    LaunchedEffect(entry, epoch) {
        while (foreground.current(epoch)) {
            update()
            delay(250)
        }
    }
    val expected = shown ?: return
    WfV1FixedDiagnostic(view, requestPresence = {
        // Only prepare can precede the system prompt. Never switch to a replacement grant on tap.
        if (foreground.current(epoch)) entry.runAfterPresenceFor(expected, true)
        update()
    }, cancel = {
        if (foreground.current(epoch)) entry.cancelWaiting()
        update()
    })
}

/** Only the product owner of a verified fixed diagnostic lease supplies these callbacks. */
@Composable
internal fun WfV1FixedDiagnostic(view: FixedDiagnosticView, requestPresence: () -> Unit, cancel: () -> Unit) {
    val state = wfFixedDiagnosticSummary(view) ?: return
    WfDiagnosticCard(R.string.wf_diagnostic_fixed_title, R.string.wf_diagnostic_fixed_start, state) { intent ->
        when (intent) {
            WfDiagnosticIntent.START -> requestPresence()
            WfDiagnosticIntent.STOP_WAITING -> cancel()
        }
    }
}
