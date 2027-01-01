package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfFullColumn
import org.wayfinder.remote.p0.ui.v1.WfHero
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.WfV1ReviewBoundary
import org.wayfinder.remote.p0.ui.v1.WfV1Theme
import org.wayfinder.remote.p0.ui.v1.flow.WfV1PairSheet
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfIsolated

@Composable
internal fun RevokedConnection(
    view: ConnectionDisplay, events: ConnectionEvents, appearance: WfV1Appearance, status: String,
) {
    WfV1Theme(appearance) {
        WfV1ReviewBoundary(allowed = false)
        WfFullColumn {
            WfHero(R.string.wf_v1_brand, R.string.wf_v1_manage, compass = true)
            WfContentCard {
                WfSectionTitle(R.string.wf_v1f_revoked)
                Text(stringResource(R.string.wf_host_repair_revoked))
                // Only this local failure may survive the revoked workspace.
                val failed = stringResource(R.string.wf_host_unbound_key_failed)
                if (status == failed) Text(failed, Modifier.semantics { liveRegion = LiveRegionMode.Polite })
                UnbindPhone(view, events)
            }
        }
    }
}

@Composable
internal fun ProductConnectionScreen(view: ConnectionDisplay, events: ConnectionEvents, tools: @Composable () -> Unit) {
    val rules = view.rules
    if (rules.needsUnbind) return
    WfSectionTitle(R.string.wf_host_connection)
    if (rules.editable) {
        Text(stringResource(R.string.wf_host_connection_trust))
        Text(stringResource(if (view.recoverySetup) R.string.wf_host_login_recover
            else R.string.wf_host_login_pair))
    }
    if (rules.authorized) {
        if (rules.canLock) ConnectionButton(R.string.wf_host_lock, view, events, ConnectionIntent.LOCK)
        else Text(stringResource(R.string.wf_host_lock_unavailable))
        PairEntry(view, events)
        ConnectionButton(R.string.wf_host_sign_out, view, events, ConnectionIntent.SIGN_OUT)
        UnbindPhone(view, events)
        tools()
        var details by remember { mutableStateOf(false) }
        WfAction(if (details) R.string.wf_setup_collapse else R.string.wf_setup_advanced,
            primary = false) { details = !details }
        if (!details) return
    }
    if (!rules.signedIn && !rules.busy)
        ConnectionButton(R.string.wf_host_guide, view, events, ConnectionIntent.GUIDE)
    if (rules.canCheck) {
        ConnectionButton(R.string.wf_host_verify_access, view, events, ConnectionIntent.VERIFY)
        if (rules.pending) {
            if (view.awaiting) PairEntry(view, events)
            else Text(stringResource(R.string.wf_host_code_hidden))
            return
        }
    }
    if (rules.editable) {
        ConnectionInput(view.domain, R.string.wf_edition_domain_label, ConnectionField.DOMAIN, view, events)
        ConnectionInput(view.issuer, R.string.wf_host_issuer, ConnectionField.ISSUER, view, events)
        ConnectionInput(view.router, R.string.wf_edition_router_label, ConnectionField.ROUTER, view, events)
        ConnectionInput(view.pin, R.string.wf_host_pin, ConnectionField.PIN, view, events)
        ConnectionInput(view.client, R.string.wf_host_public_client, ConnectionField.CLIENT, view, events)
        ConnectionButton(R.string.wf_host_login, view, events, ConnectionIntent.LOGIN, primary = true)
    } else {
        WfFieldValue(R.string.wf_host_domain, wfIsolated(view.domain))
        WfFieldValue(R.string.wf_host_router, wfIsolated(view.router), mono = true)
        WfFieldValue(R.string.wf_host_certificate, wfIsolated(view.pin.chunked(8).joinToString(" ")), mono = true)
        Text(stringResource(R.string.wf_host_change_binding))
    }
    ConnectionButton(R.string.wf_host_renew, view, events, ConnectionIntent.RENEW)
    ConnectionButton(R.string.wf_edition_copy_key_button, view, events, ConnectionIntent.COPY_PUBLIC)
    if (rules.signedIn) {
        if (!rules.authorized) ConnectionButton(R.string.wf_host_sign_out, view, events, ConnectionIntent.SIGN_OUT)
    } else {
        ConnectionButton(R.string.wf_host_clear_session, view, events, ConnectionIntent.RESET)
    }
    SavedConnection(view, events)
    if (!rules.authorized) {
        tools()
        PairEntry(view, events)
    }
    if (rules.signedIn && !rules.pending) {
        HorizontalDivider()
        ProductManualPairing("", { events.edit(ConnectionField.INVITATION, it) },
            view.phoneAlias, { events.edit(ConnectionField.ALIAS, it) }, view.importedUntil, rules.busy,
            send = { events.send(ConnectionIntent.SUBMIT) })
    }
    HorizontalDivider()
    DiagnosticControls(view, events)
}

@Composable
internal fun PairEntry(view: ConnectionDisplay, events: ConnectionEvents) {
    val rules = view.rules
    ProductPairTrigger(rules.capture, view.awaiting, rules.busy) { events.send(ConnectionIntent.SCAN) }
    PairCapture(view, events)
}

@Composable
internal fun PairCapture(view: ConnectionDisplay, events: ConnectionEvents) {
    val rules = view.rules
    if (!rules.capture) return
    val close = { events.send(ConnectionIntent.CLOSE_SCAN) }
    if (view.sheet != null) WfV1PairSheet(view.sheet, rules.busy, close, events.pair)
    else ProductCaptureEntry(view.issue, rules.busy,
        onCamera = { events.send(ConnectionIntent.CAMERA) },
        onPhoto = { events.send(ConnectionIntent.PHOTO) },
        onSettings = { events.send(ConnectionIntent.SETTINGS) },
        onManual = { events.send(ConnectionIntent.MANUAL) },
        close = close)
}

@Composable
private fun SavedConnection(view: ConnectionDisplay, events: ConnectionEvents) {
    val rules = view.rules
    Text(stringResource(R.string.wf_host_private_storage))
    if (!rules.protectedStorage && !rules.canRestore && (!rules.canSave ||
            rules.reason(ConnectionIntent.SAVE) != ConnectionBlock.LOCK_SCREEN))
        Text(stringResource(R.string.wf_host_enable_screen_lock))
    if (rules.canSave) ConnectionButton(R.string.wf_host_save, view, events, ConnectionIntent.SAVE)
    if (rules.canRestore) ConnectionButton(R.string.wf_host_restore, view, events, ConnectionIntent.RESTORE)
    if (!rules.authorized) UnbindPhone(view, events)
}

@Composable
private fun UnbindPhone(view: ConnectionDisplay, events: ConnectionEvents) {
    val rules = view.rules
    if (!rules.canUnbind) return
    var confirm by remember { mutableStateOf(false) }
    val trigger = rememberWfReviewTrigger(confirm, view.canFocus)
    WfAction(R.string.wf_workspace_unbind_phone, busy = rules.busy, primary = false, danger = true,
        focusRequester = trigger) { confirm = true }
    if (confirm) WfReviewSheet(R.string.wf_workspace_unbind_title, close = { confirm = false }, actions = {
        WfAction(R.string.wf_workspace_unbind, busy = rules.busy, danger = true) {
            confirm = false
            events.send(ConnectionIntent.UNBIND)
        }
        WfAction(R.string.wf_workspace_cancel, primary = false) { confirm = false }
    }) {
        Text(stringResource(if (rules.needsUnbind) R.string.wf_host_unbind_revoked else R.string.wf_workspace_unbind_detail))
    }
}

@Composable
private fun DiagnosticControls(view: ConnectionDisplay, events: ConnectionEvents) {
    DiagnosticsPreview(view.report, { events.send(ConnectionIntent.PREVIEW_REPORT) },
        { events.send(ConnectionIntent.SAVE_REPORT) }, { events.send(ConnectionIntent.CLOSE_REPORT) })
}

@Composable
private fun ConnectionButton(
    @StringRes label: Int, view: ConnectionDisplay, events: ConnectionEvents,
    intent: ConnectionIntent, primary: Boolean = false,
) {
    val reason = when (view.rules.reason(intent)) {
        ConnectionBlock.PROFILE_CHANGED -> stringResource(R.string.wf_host_profile_changed)
        ConnectionBlock.SIGN_IN -> stringResource(R.string.wf_host_renew_login)
        ConnectionBlock.EXPIRED -> stringResource(R.string.wf_host_renew_expired)
        ConnectionBlock.NO_RENEWAL -> stringResource(R.string.wf_host_renew_unsupported)
        ConnectionBlock.LOCK_SCREEN -> stringResource(R.string.wf_host_enable_screen_lock)
        null -> null
    }
    WfAction(label, enabled = view.rules.accepts(intent), primary = primary,
        busy = view.rules.busy, disabledReason = reason) {
        events.send(intent)
    }
}

@Composable
internal fun ConnectionInput(
    value: String, @StringRes label: Int, field: ConnectionField, view: ConnectionDisplay, events: ConnectionEvents,
) {
    val title = stringResource(label)
    val full = Modifier.fillMaxWidth()
    val accessible = full.semantics { contentDescription = title }
    OutlinedTextField(value, { events.edit(field, it) }, modifier = accessible, label = { Text(title) },
        singleLine = true, enabled = view.rules.accepts(field), keyboardOptions = KeyboardOptions(autoCorrectEnabled = false))
}
