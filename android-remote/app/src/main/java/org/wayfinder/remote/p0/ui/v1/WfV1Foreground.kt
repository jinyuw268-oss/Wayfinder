package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner

/** Old gestures and haptic callbacks cannot become current again after a pause. */
internal class WfV1Foreground(resumed: Boolean) {
    var epoch by mutableStateOf(if (resumed) Any() else null)
        private set

    fun update(resumed: Boolean) {
        epoch = if (resumed) epoch ?: Any() else null
    }

    fun current(captured: Any?) = captured != null && captured === epoch
}

@Composable
internal fun rememberWfV1Foreground(): WfV1Foreground {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val foreground = remember(lifecycle) {
        WfV1Foreground(lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED))
    }
    DisposableEffect(lifecycle, foreground) {
        val listener = LifecycleEventObserver { _, _ ->
            foreground.update(lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED))
        }
        lifecycle.addObserver(listener)
        onDispose {
            lifecycle.removeObserver(listener)
            foreground.update(false)
        }
    }
    return foreground
}
