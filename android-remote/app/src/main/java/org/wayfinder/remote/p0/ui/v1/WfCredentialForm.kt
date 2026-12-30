package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.StagedCredential
import org.wayfinder.remote.p0.privateObjectId

@Composable
internal fun WfCredentialForm(
    title: String, busy: Boolean, receipt: StagedCredential?, send: (String, ByteArray) -> Unit,
    preview: (StagedCredential) -> Unit, dismiss: () -> Unit, source: P2Row?, subscription: Boolean,
    name: (String) -> String?, version: Long?,
) = key(source?.id, subscription) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
        Text(title, Modifier.semantics { heading() }, style = WfV1Type.row)
        if (receipt != null) {
            WfCredentialReceipt(receipt, source, version, busy, name, preview, dismiss)
        } else {
            Text(stringResource(R.string.wf_stage_intro))
            if (subscription) Text(stringResource(R.string.wf_stage_token, 1024))
            if (source?.details?.kind == "chain") Text(stringResource(R.string.wf_stage_chain))
            WfCredentialEntry(source, subscription, version, busy, send)
        }
    }
}

@Composable
private fun WfCredentialEntry(
    source: P2Row?, subscription: Boolean, version: Long?,
    busy: Boolean, send: (String, ByteArray) -> Unit,
) {
    val alias = source?.let { wfCredentialName(it.id, it.alias) }
    val verified = alias != null && (version ?: 0L) > 0L
    val target = source?.id.orEmpty()
    // No snapshot, saved state, shared holder or undo history outside the private input.
    val input = remember { TextFieldState() }
    var editor by remember { mutableStateOf(WfCredentialDraft(version)) }
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val active = !busy && verified && epoch != null
    val dirty = input.text.isNotEmpty()
    val current = editor
    val display = current.reconcile(version, active, dirty)
    val live by rememberUpdatedState(active)
    val latestVersion by rememberUpdatedState(version)
    val lifecycle = LocalLifecycleOwner.current.lifecycle

    fun reset(next: WfCredentialDraft = WfCredentialDraft(latestVersion)) {
        input.edit { replace(0, length, "") }
        editor = next
    }
    DisposableEffect(lifecycle, input) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP)
                reset(editor.reconcile(latestVersion, available = false, input.text.isNotEmpty()))
        }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            input.edit { replace(0, length, "") }
        }
    }
    TrackCredentialDraft(input, dirty && active && display === current) { reset() }
    if (display !== current) {
        // Remove the field and pending review in this frame. Never render the old text for a new revision.
        SideEffect { if (editor === current) reset(display) }
        return
    }
    if (current.reset != null) {
        Text(stringResource(if (current.reset == WfCredentialReset.REVISION)
            R.string.wf_stage_reset else R.string.wf_stage_lost),
            Modifier.semantics { liveRegion = LiveRegionMode.Polite })
    }
    if (!verified) {
        Text(stringResource(R.string.wf_stage_scope_missing))
        return
    }
    val attention = stringResource(R.string.wf_stage_locked)
    val editing = current.step != WfCredentialStep.KEEP
    val reviewing = current.step == WfCredentialStep.REVIEW
    val replaceFocus = rememberWfReviewTrigger(editing, active)
    val reviewFocus = rememberWfReviewTrigger(reviewing, active && editing)
    val inputFocus = rememberCredentialInputFocus(active && editing && !reviewing)
    val focus = LocalFocusManager.current
    fun currentEditor() = editor === current && foreground.current(epoch) && live && current.version == latestVersion

    WfCredentialTarget(requireNotNull(alias), version)
    if (!editing) {
        Text(stringResource(R.string.wf_stage_preserved))
        WfAction(R.string.wf_stage_replace, primary = false, enabled = active,
            disabledReason = attention, focusRequester = replaceFocus) {
            if (currentEditor()) editor = current.edit()
        }
        return
    }
    val valid = wfCredentialTokenValid(input.text, subscription)
    val ready = current.ready(version, active, target, dirty, valid)
    val reason = when {
        !active -> attention
        !privateObjectId.matches(target) -> stringResource(R.string.wf_stage_target_required)
        !dirty -> stringResource(R.string.wf_stage_required)
        else -> null // The field already explains a rejected token.
    }
    fun stillReady() = currentEditor() && current.ready(latestVersion, live, target,
        input.text.isNotEmpty(), wfCredentialTokenValid(input.text, subscription))
    Column(Modifier.wfV1Arrival(1L, WfV1Transition.FEEDBACK),
        verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
        WfWriteOnlyField(input, active && !reviewing, !valid, focus = inputFocus)
        WfAction(R.string.wf_stage_review, enabled = ready && !reviewing,
            disabledReason = reason, focusRequester = reviewFocus) {
            if (!reviewing && stillReady()) {
                focus.clearFocus()
                editor = current.review()
            }
        }
        WfAction(R.string.wf_stage_clear, primary = false, enabled = active && !reviewing) {
            if (editor === current) reset()
        }
    }
    if (reviewing && ready) {
        val close = { if (currentEditor()) editor = current.edit() }
        WfReviewSheet(R.string.wf_stage_review, close, fullPage = wfReviewNeedsPage(1, alias.orEmpty()),
            immediate = true, actions = {
                WfAction(R.string.wf_stage_send) {
                    if (stillReady()) {
                        val bytes = input.text.toString().toByteArray(Charsets.UTF_8)
                        // On normal return the foreground channel owns and clears the buffer.
                        try {
                            reset()
                            send(target, bytes)
                        } catch (failure: Throwable) {
                            bytes.fill(0)
                            throw failure
                        }
                    }
                }
                WfAction(R.string.wf_stage_edit, primary = false, onClick = wfReviewDismiss(close))
                WfAction(R.string.wf_stage_clear, primary = false) { if (editor === current) reset() }
            }) {
        WfCredentialTarget(requireNotNull(alias), version)
            Text(stringResource(if (subscription) R.string.wf_stage_feed_review else R.string.wf_stage_line_review))
            if (!subscription) Text(stringResource(R.string.wf_stage_guarded_note))
        }
    }
}

@Composable
private fun WfCredentialTarget(alias: String, version: Long?) {
    Text(stringResource(R.string.wf_stage_object, wfIsolated(alias)), style = WfV1Type.row)
    if (version != null) Text(stringResource(R.string.wf_stage_revision, wfWholeNumber(version)))
}
