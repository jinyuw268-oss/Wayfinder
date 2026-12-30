package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.Job

/** Main-thread ownership. A cancelled job may finish after another explicit attempt starts. */
internal class WfDiagnosticWork {
    private var current: Job? = null

    fun start(next: Job) {
        cancel()
        current = next
        next.start()
    }

    fun finish(owner: Job?): Boolean {
        if (owner == null || current !== owner) return false
        current = null
        return true
    }

    fun cancel() {
        val job = current
        current = null
        job?.cancel()
    }
}

/** Stop this specific owner at pause, replacement or removal. Returning to the
 * foreground only re-evaluates local evidence and never replays the request. */
@Composable
internal fun rememberDiagnosticForeground(owner: Any, leave: () -> Unit): WfV1Foreground {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val foreground = rememberWfV1Foreground()
    DisposableEffect(owner, lifecycle) {
        val listener = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP ||
                event == Lifecycle.Event.ON_DESTROY) leave()
        }
        lifecycle.addObserver(listener)
        onDispose {
            lifecycle.removeObserver(listener)
            leave()
        }
    }
    return foreground
}
