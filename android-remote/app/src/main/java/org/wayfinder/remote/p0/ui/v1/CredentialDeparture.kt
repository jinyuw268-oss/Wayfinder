package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.R

/** A draft registers a clear action for its own lifetime. Losing the source
 * cancels any pending navigation without opening another object. */
internal class CredentialDeparture(private val prompt: (Boolean) -> Unit) {
    private var clear: (() -> Unit)? = null
    private var pending: (() -> Unit)? = null
    var ticket by mutableStateOf<Any?>(null)
        private set

    fun track(discard: () -> Unit): () -> Unit {
        cancel()
        val registered = { discard() }
        clear = registered
        return {
            if (clear === registered) {
                clear = null
                cancel()
            }
        }
    }

    fun request(leave: () -> Unit) {
        if (pending != null) return
        if (clear == null) return leave()
        pending = leave
        ticket = Any()
        prompt(true)
    }

    fun cancel(expected: Any? = ticket) {
        if (expected !== ticket) return
        pending = null
        ticket = null
        prompt(false)
    }

    fun confirm(expected: Any? = ticket) {
        if (expected !== ticket) return
        val leave = pending ?: return
        val discard = clear ?: return
        cancel()
        clear = null
        discard()
        leave()
    }
}

private val LocalDeparture = staticCompositionLocalOf<CredentialDeparture?> { null }

@Composable
internal fun rememberCredentialDeparture(): CredentialDeparture {
    val departure = remember { CredentialDeparture {} }
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val ticket = departure.ticket
    if (ticket != null && epoch == null) {
        LaunchedEffect(ticket) { departure.cancel(ticket) }
    } else if (ticket != null) key(ticket) {
        val close = { departure.cancel(ticket) }
        WfReviewSheet(R.string.wf_stage_leave_title, close, immediate = true, actions = {
            WfAction(R.string.wf_stage_leave_continue, onClick = wfReviewDismiss(close))
            WfAction(R.string.wf_stage_leave_confirm, primary = false, danger = true) {
                if (foreground.current(epoch)) departure.confirm(ticket)
            }
        }) { Text(stringResource(R.string.wf_stage_leave_message)) }
    }
    return departure
}

@Composable
internal fun rememberCredentialInputFocus(allowed: Boolean) =
    rememberWfReviewTrigger(LocalDeparture.current?.ticket != null, allowed)

@Composable
internal fun CredentialDepartureScope(departure: CredentialDeparture, content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalDeparture provides departure, content = content)
}

@Composable
internal fun TrackCredentialDraft(owner: Any?, active: Boolean, discard: () -> Unit) {
    val departure = LocalDeparture.current
    val latest by rememberUpdatedState(discard)
    DisposableEffect(departure, owner, active) {
        val release = if (active) departure?.track { latest() } else null
        onDispose { release?.invoke() }
    }
}
