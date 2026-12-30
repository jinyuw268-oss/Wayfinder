package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.InputTransformation
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.foundation.text.input.maxLength
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SecureTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner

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

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ProductAccessSecret(
    input: TextFieldState, @StringRes title: Int, limit: Int, enabled: Boolean, error: String?,
    focus: FocusRequester? = null,
) {
    val label = stringResource(title)
    Text(label, Modifier.clearAndSetSemantics {}, style = MaterialTheme.typography.labelLarge)
    SecureTextField(
        state = input, enabled = enabled, isError = error != null,
        modifier = Modifier.fillMaxWidth()
            .then(if (focus == null) Modifier else Modifier.focusRequester(focus))
            .semantics { contentDescription = label },
        textObfuscationMode = TextObfuscationMode.Hidden,
        inputTransformation = InputTransformation.maxLength(limit),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
    )
    if (error != null) Text(error, color = MaterialTheme.colorScheme.error)
}
