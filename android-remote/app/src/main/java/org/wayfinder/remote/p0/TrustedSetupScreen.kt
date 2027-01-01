package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfFullColumn
import org.wayfinder.remote.p0.ui.v1.WfRadioOption
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfRouterPassword
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.WfV1Theme
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfTime
import org.wayfinder.remote.p0.ui.v1.wfV1PredictiveBack

@Composable
internal fun TrustedSetupScreen(view: SetupDisplay, appearance: WfV1Appearance) {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch ?: return
    val step = view.step
    val send: (SetupAction) -> Unit = { event ->
        if (foreground.current(epoch)) view.send(event)
        else if (event is SetupAction.Verify) event.secret.fill(0)
    }
    WfV1Theme(appearance) {
        key(step, epoch) {
            if (step is SetupStep.Password) {
                PasswordEntry(step, send)
            } else {
                val back = { send(SetupAction.Back) }
                Box(Modifier.fillMaxSize().wfV1PredictiveBack(true, 0L, back)) {
                    WfFullColumn {
                        when (step) {
                            is SetupStep.Available -> WfContentCard {
                                WfSectionTitle(R.string.wf_setup_available)
                                Text(stringResource(R.string.wf_setup_remote_help))
                                Text(stringResource(R.string.wf_setup_free_only))
                                WfAction(R.string.wf_setup_connect) { send(SetupAction.Start) }
                            }
                            is SetupStep.Authorize -> WfContentCard {
                                WfSectionTitle(R.string.wf_setup_wait_cf)
                                Text(stringResource(R.string.wf_setup_wait_cf_help))
                                WfFieldValue(R.string.wf_setup_device_code, step.code, mono = true)
                                WfAction(R.string.wf_setup_browser_continue) { send(SetupAction.Browser) }
                            }
                            is SetupStep.Choose -> DomainChoice(step, send)
                            is SetupStep.Review -> BindingReview(step, view, send)
                            is SetupStep.Phones -> RegisteredPhones(step, send)
                            is SetupStep.Remove -> WfContentCard {
                                WfSectionTitle(R.string.wf_setup_lost)
                                PhoneInfo(step.phone)
                                Text(stringResource(R.string.wf_setup_lost_help))
                                WfAction(R.string.wf_setup_revoke_now, danger = true) { send(SetupAction.Revoke) }
                            }
                            is SetupStep.Access -> WfContentCard {
                                WfSectionTitle(R.string.wf_setup_wait_access)
                                Text(stringResource(R.string.wf_setup_wait_access_help))
                                WfAction(R.string.wf_setup_reopen) { send(SetupAction.Browser) }
                                AuthenticatorHelp(send)
                            }
                            is SetupStep.Stopped -> WfContentCard {
                                WfSectionTitle(R.string.wf_setup_stop_title)
                                SetupMessage(step.reason)
                                if (step.reason !in setOf(SetupIssue.SAVED, SetupIssue.UNSUPPORTED, SetupIssue.INVALID,
                                        SetupIssue.CF_CLEANUP))
                                    WfAction(R.string.wf_setup_retry) { send(SetupAction.Again) }
                            }
                            is SetupStep.Waiting -> WfContentCard {
                                WfSectionTitle(step.work.label,
                                    Modifier.semantics { liveRegion = LiveRegionMode.Polite })
                                Text(stringResource(R.string.wf_setup_work_help))
                                if (step.work in setOf(SetupWork.APPLY, SetupWork.CONFIRM,
                                        SetupWork.THAW, SetupWork.REVOKE))
                                    Text(stringResource(R.string.wf_setup_uncertain_exit))
                            }
                            is SetupStep.Password -> Unit
                        }
                        WfAction(when (step) {
                            is SetupStep.Phones -> R.string.wf_v1_back
                            is SetupStep.Remove -> R.string.wf_workspace_cancel
                            else -> R.string.wf_setup_exit
                        }, primary = false, onClick = back)
                    }
                }
            }
        }
    }
}

@Composable
private fun PasswordEntry(step: SetupStep.Password, send: (SetupAction) -> Unit) {
    val input = rememberAccessInput()
    var discard by remember { mutableStateOf(false) }
    var invalid by remember { mutableStateOf(false) }
    // A window focus transition or the foreground epoch above discards consent.
    var reveal by remember(LocalWindowInfo.current.isWindowFocused) { mutableStateOf(false) }
    val back = {
        reveal = false
        if (input.text.isNotEmpty()) discard = true else send(SetupAction.Exit)
    }
    Box(Modifier.fillMaxSize().wfV1PredictiveBack(!discard, 0L, back)) {
        WfFullColumn {
            WfContentCard {
                WfSectionTitle(R.string.wf_setup_verify_title)
                if (step.issue == SetupIssue.RECONNECT) {
                    Text(stringResource(R.string.wf_setup_reconnect), Modifier.semantics { liveRegion = LiveRegionMode.Polite })
                } else {
                    Text(stringResource(R.string.wf_setup_verify_help))
                    step.issue?.let { SetupMessage(it) }
                }
                WfRouterPassword(input, !discard, invalid, reveal) { reveal = it }
                WfAction(R.string.wf_setup_verify, enabled = !discard && input.text.isNotEmpty()) {
                    reveal = false
                    val bytes = setupSecret(input.text)
                    invalid = bytes == null
                    input.eraseAccessInput()
                    if (bytes != null) send(SetupAction.Verify(bytes))
                }
                Text(stringResource(R.string.wf_setup_secret_help), style = MaterialTheme.typography.bodyMedium)
            }
            WfAction(R.string.wf_v1_back, primary = false, onClick = back)
        }
    }
    if (discard) WfReviewSheet(title = R.string.wf_setup_discard_title, close = { discard = false }, actions = {
        WfAction(R.string.wf_setup_discard, danger = true) {
            input.eraseAccessInput()
            send(SetupAction.Exit)
        }
        WfAction(R.string.wf_setup_continue, primary = false) { discard = false }
    }) {}
}

@Composable
private fun DomainChoice(step: SetupStep.Choose, send: (SetupAction) -> Unit) {
    var selected by remember { mutableStateOf(step.zones.singleOrNull()) }
    var pick by remember { mutableStateOf(false) }
    WfContentCard {
        WfSectionTitle(R.string.wf_setup_choose)
        if (step.zones.size in 2..4) Column(Modifier.fillMaxWidth().selectableGroup()) {
            step.zones.forEach { zone ->
                WfRadioOption(wfIsolated(zone), selected == zone, Modifier.fillMaxWidth()) { selected = zone }
            }
        }
        selected?.let { WfFieldValue(R.string.wf_setup_zone, wfIsolated("wayfinder.$it")) }
        if (step.zones.size > 4)
            WfAction(if (selected == null) R.string.wf_setup_zone_pick else R.string.wf_setup_change_zone,
                primary = selected == null) { pick = true }
        Text(stringResource(R.string.wf_setup_zone_help, wfIsolated(step.email)))
        Text(stringResource(R.string.wf_setup_confirm_plan))
        val zone = selected
        if (zone != null) WfAction(R.string.wf_setup_enable) {
            send(SetupAction.Select(zone, freeConfirmed = true))
        }
    }
    if (pick) WfReviewSheet(
        title = R.string.wf_setup_zone_pick, fullPage = true, close = { pick = false },
        actions = { WfAction(R.string.wf_workspace_cancel, primary = false) { pick = false } },
    ) {
        var filter by remember { mutableStateOf("") }
        if (step.zones.size > 8) OutlinedTextField(
            filter, { filter = it.take(243) }, label = { Text(stringResource(R.string.wf_setup_zone_filter)) },
            modifier = Modifier.fillMaxWidth(), singleLine = true, keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
        )
        val zones = step.zones.filter { it.contains(filter, ignoreCase = true) }
        if (zones.isEmpty()) Text(stringResource(R.string.wf_setup_zone_empty))
        Column(Modifier.fillMaxWidth().selectableGroup()) {
            zones.forEach { zone ->
                WfRadioOption(wfIsolated(zone), selected == zone, Modifier.fillMaxWidth()) {
                    selected = zone
                    pick = false
                }
            }
        }
    }
}

@Composable
private fun AuthenticatorHelp(send: (SetupAction) -> Unit) {
    Text(stringResource(R.string.wf_setup_authenticator_help), style = MaterialTheme.typography.bodyMedium)
    WfAction(R.string.wf_setup_enroll_authenticator, primary = false) { send(SetupAction.EnrollAuthenticator) }
}

@Composable
private fun BindingReview(step: SetupStep.Review, view: SetupDisplay, send: (SetupAction) -> Unit) {
    var maintain by remember(view.canConfirm) { mutableStateOf(false) }
    WfContentCard {
        WfSectionTitle(when {
            step.frozen -> R.string.wf_setup_frozen
            step.existing -> R.string.wf_setup_existing
            else -> R.string.wf_setup_review
        })
        WfFieldValue(R.string.wf_setup_remote, wfIsolated(step.host))
        step.issue?.let { SetupMessage(it) }
        if (!step.frozen && step.issue == SetupIssue.ACCESS) AuthenticatorHelp(send)
        if (step.frozen) {
            Text(stringResource(R.string.wf_setup_thaw_help))
            WfAction(R.string.wf_setup_phones, primary = false) { send(SetupAction.Phones) }
            WfAction(R.string.wf_setup_thaw) { send(SetupAction.Thaw) }
        } else {
            if (step.existing) {
                Text(stringResource(R.string.wf_setup_keep))
            } else {
                WfFieldValue(R.string.wf_setup_device, wfIsolated(step.alias))
                val scope = step.scope.map {
                    when (it) {
                        "home" -> stringResource(R.string.wf_setup_home)
                        "catalog" -> stringResource(R.string.wf_setup_catalog)
                        else -> wfIsolated(it)
                    }
                }
                WfFieldValue(R.string.wf_setup_scope, scope.joinToString("、"))
                if (step.maintenance.isNotEmpty() && view.canConfirm) {
                    Column(Modifier.fillMaxWidth().selectableGroup()) {
                        WfRadioOption(stringResource(R.string.wf_setup_read_only), !maintain, Modifier.fillMaxWidth()) {
                            maintain = false
                        }
                        WfRadioOption(stringResource(R.string.wf_setup_allow), maintain, Modifier.fillMaxWidth()) {
                            maintain = true
                        }
                    }
                    if (maintain) {
                        Text(step.maintenance.joinToString("、") { wfIsolated(it) })
                        Text(stringResource(R.string.wf_setup_maintenance_help))
                    }
                } else Text(stringResource(if (step.maintenance.isEmpty()) R.string.wf_setup_read_only
                    else R.string.wf_setup_unavailable_lock))
            }
            if (!view.protectedStorage) Text(stringResource(R.string.wf_host_save_security_required))
            Text(stringResource(if (step.loginReady) R.string.wf_setup_reconnect_review else R.string.wf_setup_bind_help),
                style = MaterialTheme.typography.bodyMedium)
            WfAction(if (step.existing) R.string.wf_setup_sign_in else R.string.wf_setup_confirm) {
                send(SetupAction.Bind(maintain = maintain && view.canConfirm))
            }
        }
    }
    if (!step.frozen && !step.loginReady)
        WfAction(R.string.wf_setup_phones, primary = false) { send(SetupAction.Phones) }
}

@Composable
private fun RegisteredPhones(step: SetupStep.Phones, send: (SetupAction) -> Unit) {
    WfSectionTitle(R.string.wf_setup_list)
    if (step.revoked) Text(stringResource(R.string.wf_setup_revoked),
        Modifier.semantics { liveRegion = LiveRegionMode.Polite })
    Text(stringResource(R.string.wf_setup_list_help))
    if (step.phones.isEmpty()) Text(stringResource(R.string.wf_setup_empty))
    for (phone in step.phones) key(phone.id) {
        WfContentCard {
            PhoneInfo(phone)
            if (phone.self) Text(stringResource(R.string.wf_setup_self))
            else WfAction(R.string.wf_setup_revoke, primary = false, danger = true) { send(SetupAction.Remove(phone)) }
        }
    }
}

@Composable
private fun PhoneInfo(phone: SetupPhone) {
    val role = stringResource(when (phone.role) {
        SetupRole.VIEWER -> R.string.wf_setup_viewer
        SetupRole.MAINTAINER -> R.string.wf_setup_maintainer
        SetupRole.ADMINISTRATOR -> R.string.wf_setup_admin
    })
    Text(registeredPhoneLabel(phone.id, phone.alias), style = MaterialTheme.typography.titleMedium)
    Text(stringResource(R.string.wf_setup_registered, role, wfTime(phone.registeredAt)))
    Text(stringResource(R.string.wf_setup_summary, wfIsolated(phone.id.take(12))))
}

@Composable
private fun SetupMessage(reason: SetupIssue) {
    Text(stringResource(reason.label), Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        color = MaterialTheme.colorScheme.error)
}

@get:StringRes
private val SetupWork.label: Int get() = when (this) {
    SetupWork.VERIFY -> R.string.wf_setup_busy_verify
    SetupWork.PREPARE -> R.string.wf_setup_busy_prepare
    SetupWork.APPLY -> R.string.wf_setup_busy_apply
    SetupWork.THAW -> R.string.wf_setup_busy_thaw
    SetupWork.PHONES -> R.string.wf_setup_busy_phones
    SetupWork.REVOKE -> R.string.wf_setup_busy_revoke
    SetupWork.SIGN_IN -> R.string.wf_setup_busy_sign_in
    SetupWork.REDEEM -> R.string.wf_setup_busy_redeem
    SetupWork.RECHECK -> R.string.wf_setup_busy_recheck
    SetupWork.BIND -> R.string.wf_setup_busy_bind
    SetupWork.CLAIM -> R.string.wf_setup_busy_claim
    SetupWork.CONFIRM -> R.string.wf_setup_busy_confirm
    SetupWork.CHECK -> R.string.wf_setup_busy_check
}

@get:StringRes
private val SetupIssue.label: Int get() = when (this) {
    SetupIssue.INVALID -> R.string.wf_setup_invalid
    SetupIssue.NETWORK -> R.string.wf_setup_network
    SetupIssue.DENIED -> R.string.wf_setup_denied
    SetupIssue.EXPIRED -> R.string.wf_setup_expired
    SetupIssue.UNAVAILABLE -> R.string.wf_setup_unavailable
    SetupIssue.CONFLICT -> R.string.wf_setup_conflict
    SetupIssue.UNSUPPORTED -> R.string.wf_setup_unsupported
    SetupIssue.BUSY -> R.string.wf_setup_busy
    SetupIssue.SAVED -> R.string.wf_setup_saved
    SetupIssue.ACCESS -> R.string.wf_setup_access
    SetupIssue.BROWSER -> R.string.wf_setup_browser
    SetupIssue.INTERRUPTED -> R.string.wf_setup_interrupted
    SetupIssue.LOGIN_INTERRUPTED -> R.string.wf_setup_login_interrupted
    SetupIssue.REQUEST_REFUSED -> R.string.wf_setup_request_refused
    SetupIssue.LOGIN_EXPIRED -> R.string.wf_setup_login_expired
    SetupIssue.LOGIN_REJECTED -> R.string.wf_setup_login_rejected
    SetupIssue.LOGIN_SERVICE -> R.string.wf_setup_login_service
    SetupIssue.LOGIN_RESPONSE -> R.string.wf_setup_login_response
    SetupIssue.LOCAL_INTERRUPTED -> R.string.wf_setup_local_interrupted
    SetupIssue.RECONNECT -> R.string.wf_setup_reconnect
    SetupIssue.RECONNECT_MISMATCH -> R.string.wf_setup_reconnect_mismatch
    SetupIssue.RECHECK_EXPIRED -> R.string.wf_setup_recheck_expired
    SetupIssue.RECHECK_NETWORK -> R.string.wf_setup_recheck_network
    SetupIssue.RECHECK_PAUSED -> R.string.wf_setup_recheck_paused
    SetupIssue.INVITE_INTERRUPTED -> R.string.wf_setup_invite_interrupted
    SetupIssue.CLAIM_INTERRUPTED -> R.string.wf_setup_claim_interrupted
    SetupIssue.CLAIM_EXPIRED -> R.string.wf_setup_claim_expired
    SetupIssue.UNCERTAIN -> R.string.wf_setup_uncertain
    SetupIssue.REVOKE_UNKNOWN -> R.string.wf_setup_revoke_unknown
    SetupIssue.AUTHORITY -> R.string.wf_setup_authority
    SetupIssue.CF_AUTH -> R.string.wf_setup_cf_auth
    SetupIssue.CF_ACCOUNT_MFA -> R.string.wf_setup_cf_account_mfa
    SetupIssue.CF_ACCOUNT -> R.string.wf_setup_cf_account
    SetupIssue.CF_FREE -> R.string.wf_setup_cf_free
    SetupIssue.CF_LOGIN_MFA -> R.string.wf_setup_cf_login_mfa
    SetupIssue.CF_LAUNCHER -> R.string.wf_setup_cf_launcher
    SetupIssue.CF_ZONE -> R.string.wf_setup_cf_zone
    SetupIssue.CF_CLOUD -> R.string.wf_setup_cf_cloud
    SetupIssue.CF_INSTALL -> R.string.wf_setup_cf_install
    SetupIssue.CF_CLEANUP -> R.string.wf_setup_cf_cleanup
}
