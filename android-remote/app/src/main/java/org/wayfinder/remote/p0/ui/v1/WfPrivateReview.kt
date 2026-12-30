package org.wayfinder.remote.p0.ui.v1

import android.os.SystemClock
import android.view.ViewTreeObserver
import androidx.annotation.StringRes
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import java.time.Instant
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.R

/** Attach inside the secure dialog. Opening a dialog takes focus from its parent Activity. */
@Composable
internal fun WfPrivateSurface(
    until: Instant?, dismiss: () -> Unit, content: @Composable (live: () -> Boolean, end: Instant) -> Unit,
) {
    val view = LocalView.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val close by rememberUpdatedState(dismiss)
    val window = remember(view, until) { WfPrivateWindow(Instant.now(), SystemClock.elapsedRealtime(), until) }
    var active by remember(window) {
        mutableStateOf(view.hasWindowFocus() && lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED))
    }
    fun finish() {
        if (window.close()) {
            active = false
            close()
        }
    }
    fun live() = active && view.isAttachedToWindow && view.hasWindowFocus() &&
        lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) &&
        window.usable(Instant.now(), SystemClock.elapsedRealtime())

    DisposableEffect(window, lifecycle) {
        val focus = ViewTreeObserver.OnWindowFocusChangeListener { focused ->
            if (!focused) finish() else if (lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) &&
                window.usable(Instant.now(), SystemClock.elapsedRealtime())) active = true
        }
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP) finish()
            if (event == Lifecycle.Event.ON_RESUME && view.hasWindowFocus() &&
                window.usable(Instant.now(), SystemClock.elapsedRealtime())) active = true
        }
        lifecycle.addObserver(observer)
        val tree = view.viewTreeObserver
        tree.addOnWindowFocusChangeListener(focus)
        if (view.hasWindowFocus() && lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) active = true
        onDispose {
            window.close()
            lifecycle.removeObserver(observer)
            if (tree.isAlive) tree.removeOnWindowFocusChangeListener(focus)
        }
    }
    LaunchedEffect(window) {
        while (window.usable(Instant.now(), SystemClock.elapsedRealtime())) {
            val remaining = wfNextRemainingTick(window.displayUntil, Instant.now()) ?: break
            delay(remaining)
        }
        finish()
    }
    if (live()) content(::live, window.displayUntil)
}

@Composable
internal fun rememberRecoveryInput(): TextFieldState {
    val input = remember { TextFieldState() }
    DisposableEffect(input) { onDispose { input.clearRecoveryInput() } }
    return input
}

internal fun TextFieldState.clearRecoveryInput() {
    edit { replace(0, length, "") }
}

@StringRes
internal fun wfGlyphLabel(symbol: Char): Int = when (symbol) {
    in 'A'..'Z' -> R.string.wf_private_upper
    in 'a'..'z' -> R.string.wf_private_lower
    in '0'..'9' -> R.string.wf_private_digit
    '-' -> R.string.wf_private_hyphen
    '_' -> R.string.wf_private_underscore
    '.' -> R.string.wf_private_dot
    ':' -> R.string.wf_private_colon
    '/' -> R.string.wf_private_slash
    else -> R.string.wf_private_symbol
}

/** Visual disclosure and screen-reader disclosure are separate, explicit decisions.
 * No focus transfer, live region or automatic speech. The accessibility tree gets
 * at most one selected symbol, cleared on timeout, hiding or loss of the dialog. */
@Composable
internal fun WfPrivateValue(
    @StringRes title: Int, value: String, live: () -> Boolean,
    @StringRes show: Int = R.string.wf_private_show, group: Int = 0,
) {
    if (value.isEmpty()) return
    var visible by remember(title) { mutableStateOf(false) }
    var selection by remember(title) { mutableStateOf<WfCharacterSelection?>(null) }
    var position by remember(title) { mutableIntStateOf(0) }
    val selected = selection
    LaunchedEffect(selected) {
        if (selected != null) {
            delay(WF_CHARACTER_WINDOW_MS)
            if (selection === selected) selection = null
        }
    }
    val label = stringResource(title)
    Text(label, style = MaterialTheme.typography.titleMedium)
    if (visible) {
        val notice = stringResource(R.string.wf_recovery_private_review)
        Text(if (group > 0) value.chunked(group).joinToString(" ") else value,
            modifier = Modifier.clearAndSetSemantics { contentDescription = notice },
            fontFamily = FontFamily.Monospace)
    }
    WfAction(if (visible) R.string.wf_private_hide else show, primary = false) {
        if (live()) {
            visible = !visible
            selection = null
            position = 0
        }
    }
    Text(stringResource(R.string.wf_private_reader_help), style = MaterialTheme.typography.bodyMedium)
    fun choose(index: Int) {
        if (!live() || index !in value.indices) return
        position = index
        selection = WfCharacterSelection(index, SystemClock.elapsedRealtime())
    }
    val symbol = wfSelectedCharacter(value, selected, SystemClock.elapsedRealtime(), live())
    if (symbol != null) {
        val spoken = stringResource(wfGlyphLabel(symbol), symbol.toString())
        val single = stringResource(R.string.wf_private_one, label, wfWholeNumber(position + 1), spoken)
        Text(single, modifier = Modifier.clearAndSetSemantics { contentDescription = single })
    }
    val index = if (symbol != null && position < value.lastIndex) position + 1 else position
    WfAction(stringResource(R.string.wf_private_next, label, wfWholeNumber(index + 1), wfWholeNumber(value.length)),
        primary = false) { choose(index) }
    if (position > 0) WfAction(R.string.wf_private_previous, primary = false) { choose(position - 1) }
    if (symbol != null || position != 0) WfAction(R.string.wf_private_stop, primary = false) {
        selection = null
        position = 0
    }
}
