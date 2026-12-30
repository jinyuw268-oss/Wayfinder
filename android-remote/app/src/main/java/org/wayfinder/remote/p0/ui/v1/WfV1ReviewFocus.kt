package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.platform.LocalWindowInfo

/** No return on a first render, a missing target, a revoked scope or a replacement window. */
internal class WfReviewReturn {
    private var pending = false

    fun update(open: Boolean, allowed: Boolean, focused: Boolean, ready: Boolean = true): Boolean {
        if (!allowed || open) {
            pending = allowed && open
            return false
        }
        // A disabled opener cannot take focus yet. A lost permission cancels it above.
        if (!pending || !focused || !ready) return false
        pending = false
        return true
    }
}

/** Keep in the owner's composition and attach the requester only to the originating control. */
@Composable
internal fun rememberWfReviewTrigger(
    open: Boolean, allowed: Boolean = true, ready: Boolean = true,
): FocusRequester {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val window = LocalWindowInfo.current
    val focused = window.isWindowFocused
    val target = remember { FocusRequester() }
    val gate = remember(epoch) { WfReviewReturn() }
    LaunchedEffect(open, allowed, focused, ready, gate) {
        if (!open && allowed && focused && ready) withFrameNanos { }
        if (gate.update(open, allowed && foreground.current(epoch), window.isWindowFocused, ready)) {
            try {
                target.requestFocus()
            } catch (_: IllegalStateException) {
                // The list can remove the originating row during the same frame.
                // Leave the current destination in charge of its fallback heading.
            }
        }
    }
    return target
}
