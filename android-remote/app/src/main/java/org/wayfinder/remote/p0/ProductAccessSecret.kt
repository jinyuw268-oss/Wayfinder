package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import org.wayfinder.remote.p0.ui.v1.WfSecureEntry

internal fun TextFieldState.eraseAccessInput() = edit { replace(0, length, "") }

/** Never use saved state for an invitation or a confirmation code. */
@Composable
internal fun rememberAccessInput(initial: String = ""): TextFieldState {
    val input = remember { TextFieldState(initial) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(input, lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE) input.eraseAccessInput()
        }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            input.eraseAccessInput()
        }
    }
    return input
}

@Composable
internal fun ProductAccessSecret(
    input: TextFieldState, @StringRes title: Int, limit: Int, enabled: Boolean, error: String?,
    focus: FocusRequester? = null,
) = WfSecureEntry(input, enabled, stringResource(title), error, limit, focus)
