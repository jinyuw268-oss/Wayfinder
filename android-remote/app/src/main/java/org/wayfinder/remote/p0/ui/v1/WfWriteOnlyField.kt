package org.wayfinder.remote.p0.ui.v1

import android.view.View
import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.InputTransformation
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.foundation.text.input.maxLength
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SecureTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.error
import androidx.compose.ui.semantics.getTextLayoutResult
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setSelection
import androidx.compose.ui.semantics.textSelectionRange
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.KeyboardType
import java.time.Instant
import org.wayfinder.remote.p0.CredentialStageIssue
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.stageCurrent
import org.wayfinder.remote.p0.stageReferenceLabel

internal val CredentialStageIssue.messageId: Int
    get() = when (this) {
        CredentialStageIssue.UNSUPPORTED -> R.string.wf_stage_unsupported
        CredentialStageIssue.UNVERIFIED -> R.string.wf_stage_unverified
        CredentialStageIssue.EXPIRED -> R.string.wf_stage_expired
        CredentialStageIssue.DENIED -> R.string.wf_stage_denied
        CredentialStageIssue.CANCELLED -> R.string.wf_stage_cancelled
        CredentialStageIssue.INVALID_TOKEN -> R.string.wf_stage_invalid_token
        CredentialStageIssue.CHANGED -> R.string.wf_stage_changed
    }

@Composable
internal fun WfWriteOnlyField(
    input: TextFieldState, enabled: Boolean, invalid: Boolean,
    @StringRes title: Int = R.string.wf_stage_input, maxLength: Int = 1024,
    @StringRes errorText: Int = R.string.wf_stage_invalid_token,
    focus: FocusRequester? = null,
) {
    val label = stringResource(title)
    val errorLabel = if (invalid) stringResource(errorText) else null
    WfSecureEntry(input, enabled, label, errorLabel, maxLength, focus)
}

private fun CharSequence.isEntryBoundary(offset: Int): Boolean =
    offset in 0..length && (offset == 0 || offset == length || !Character.isSurrogatePair(this[offset - 1], this[offset]))

@Composable
internal fun WfSecureEntry(
    input: TextFieldState, enabled: Boolean, label: String, errorLabel: String?,
    maxLength: Int, focus: FocusRequester?,
) {
    Text(label, style = MaterialTheme.typography.labelLarge, modifier = Modifier.clearAndSetSemantics {})
    val modifier = if (focus != null) Modifier.focusRequester(focus) else Modifier
    SecureEditor(input, enabled, label, errorLabel, maxLength, modifier.fillMaxWidth(), revealed = false)
    SecureError(errorLabel)
}

/** Only the administrator's own local setup password has a visual reveal control. */
@Composable
internal fun WfRouterPassword(
    input: TextFieldState, enabled: Boolean, invalid: Boolean,
    reveal: Boolean, onReveal: (Boolean) -> Unit,
) {
    val label = stringResource(R.string.wf_setup_password)
    val error = if (invalid) stringResource(R.string.wf_setup_password_invalid) else null
    val focus = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    val window = LocalWindowInfo.current
    val visible = enabled && focused && window.isWindowFocused && reveal
    val action = stringResource(if (visible) R.string.wf_setup_hide_password else R.string.wf_setup_show_password)
    // SecureTextField advertises a password to Android autofill. This single-step
    // screen must never offer the router password to a save service.
    val host = LocalView.current
    DisposableEffect(host) {
        val previous = host.importantForAutofill
        host.importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
        onDispose { host.importantForAutofill = previous }
    }
    Text(label, style = MaterialTheme.typography.labelLarge, modifier = Modifier.clearAndSetSemantics {})
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(WfV1Space.actionGap),
        verticalAlignment = Alignment.CenterVertically) {
        SecureEditor(input, enabled, label, error, 256, Modifier.weight(1f).focusRequester(focus)
            .onFocusChanged {
                focused = it.isFocused
                if (!it.isFocused) onReveal(false)
            }, revealed = visible)
        TextButton(
            enabled = enabled && window.isWindowFocused,
            modifier = Modifier.sizeIn(minWidth = WfV1Size.minTap, minHeight = WfV1Size.minTap)
                .semantics { contentDescription = action },
            contentPadding = PaddingValues(WfV1Space.iconGap),
            onClick = {
                // Keyboard users may have tabbed out of the editor to this button.
                onReveal(!visible && window.isWindowFocused && (focused || focus.requestFocus(FocusDirection.Enter)))
            },
        ) {
            Text(stringResource(if (visible) R.string.wf_setup_hide else R.string.wf_setup_show),
                Modifier.clearAndSetSemantics {})
        }
    }
    SecureError(error)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SecureEditor(
    input: TextFieldState, enabled: Boolean, label: String, errorLabel: String?,
    maxLength: Int, modifier: Modifier, revealed: Boolean,
) {
    SecureTextField(
        state = input,
        enabled = enabled,
        modifier = modifier.heightIn(min = WfV1Size.minTap)
            .semantics {
                // The password flag alone does not redact the accessible value. Keep UTF-16
                // offsets aligned with the editor so selection and replacement still work.
                val hidden = AnnotatedString("•".repeat(input.text.length))
                this[SemanticsProperties.EditableText] = hidden
                this[SemanticsProperties.InputText] = hidden
                // A visible layout contains the unmasked text even though the node is private.
                if (revealed) getTextLayoutResult { false }
                textSelectionRange = input.selection
                // The visual password mask uses one dot per code point. Accessibility actions
                // address the UTF-16 mask above, so do not remap them via the visual mask.
                setSelection { start, end, _ ->
                    val text = input.text
                    if (!enabled || !text.isEntryBoundary(start) || !text.isEntryBoundary(end)) {
                        return@setSelection false
                    }
                    val range = TextRange(start, end)
                    if (input.selection != range) input.edit { selection = range }
                    true
                }
                contentDescription = label
                if (errorLabel != null) error(errorLabel)
            },
        textObfuscationMode = if (revealed) TextObfuscationMode.Visible else TextObfuscationMode.Hidden,
        inputTransformation = InputTransformation.maxLength(maxLength),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
        isError = errorLabel != null,
    )
}

@Composable
private fun SecureError(errorLabel: String?) {
    if (errorLabel != null) Text(
        errorLabel,
        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        color = MaterialTheme.colorScheme.error,
    )
}

@Composable
internal fun WfStagedReference(reference: String, until: Instant?, now: Instant) {
    if (until == null || !stageCurrent(until, now)) {
        Text(
            stringResource(if (until == null) R.string.wf_stage_unknown else R.string.wf_stage_invalid),
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
            color = MaterialTheme.colorScheme.error,
        )
        return
    }
    val hidden = stringResource(R.string.wf_stage_hidden)
    Text(
        stringResource(R.string.wf_stage_reference, stageReferenceLabel(reference)),
        modifier = Modifier.clearAndSetSemantics { contentDescription = hidden },
    )
    Text(stringResource(R.string.wf_stage_expiry, wfIsolated(wfSampleAt(until))))
    WfV1Remaining(until, now = now, secondsText = R.string.wf_stage_seconds)
}
