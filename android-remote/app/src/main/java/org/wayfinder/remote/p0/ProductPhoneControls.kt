package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfPrivateSurface
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.flow.WfPhoneFingerprint
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfAccountOverview
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.wfSettingsRoleLabel
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

/** Old clients used a role-like default even for viewers. Keep the real alias and
 * identity untouched, and only relabel an exact default for this fingerprint. */
internal fun phoneDisplayAlias(id: String, alias: String, oldName: String, name: String): String {
    val suffix = " · " + id.take(6)
    return if (fullDeviceId.matches(id) && alias == oldName + suffix) name + suffix else alias
}

@Composable
internal fun registeredPhoneLabel(id: String, alias: String) = wfIsolated(phoneDisplayAlias(
    id, alias, stringResource(R.string.wf_phone_legacy_name), stringResource(R.string.wf_setup_phone_name),
))

/** A matching label or an equal replacement page cannot renew this decision. */
internal class PhoneReview(
    private val source: P2ReadSnapshot, private val actor: String, private val phone: ProductPhone,
) {
    private var available = true
    fun target(current: P2ReadSnapshot, ownId: String?, busy: Boolean): ProductPhone? =
        phone.takeIf { available && !busy && source === current && ownId == actor &&
            fullDeviceId.matches(it.id) && it.revocableBy(current, actor) }

    fun take(current: P2ReadSnapshot, ownId: String?, busy: Boolean): ProductPhone? {
        val selected = target(current, ownId, busy)
        available = false
        return selected
    }

    fun cancel() { available = false }
    override fun toString() = "[private phone review]"
}

@StringRes
private fun scopeLabel(capability: P2Capability): Int = when (capability) {
    P2Capability.P0_SNAPSHOT -> R.string.wf_recovery_scope_snapshot
    P2Capability.OVERVIEW -> R.string.wf_recovery_scope_overview
    P2Capability.HEALTH -> R.string.wf_recovery_scope_health
    P2Capability.POLICY -> R.string.wf_v1_policy
    P2Capability.PROXIES -> R.string.wf_recovery_scope_nodes
    P2Capability.STRICT -> R.string.wf_recovery_scope_terminals
    P2Capability.SUBSCRIPTIONS -> R.string.wf_recovery_scope_subscriptions
    P2Capability.EVENTS -> R.string.wf_recovery_scope_events
}

@Composable
internal fun ProductPhoneControls(
    packet: P2ReadSnapshot, busy: Boolean, ownId: String?, allowed: Set<P2Capability>,
    revoke: (ProductPhone) -> Unit, recovery: () -> Unit, oldPhone: OldPhoneOpener?,
) {
    if (wfAccountOverview(packet) == null || P2Capability.OVERVIEW !in allowed) {
        Text(stringResource(R.string.wf_settings_refresh_reason))
        return
    }
    val current by rememberUpdatedState(packet)
    val actor by rememberUpdatedState(ownId)
    val waiting by rememberUpdatedState(busy)
    var selected by remember(packet, ownId, busy) { mutableStateOf<PhoneReview?>(null) }
    WfFieldValue(R.string.wf_settings_role, stringResource(wfSettingsRoleLabel(packet.details.role)))
    val scopes = P2Capability.entries.filter { it in allowed }.map { stringResource(scopeLabel(it)) }
    WfFieldValue(R.string.wf_phone_scope, scopes.joinToString(stringResource(R.string.wf_phone_separator)))
    val devices = packet.details.phones.orEmpty()
    if (devices.isEmpty()) Text(stringResource(R.string.wf_phone_missing))
    for ((index, phone) in devices.withIndex()) key(phone.id) {
        HorizontalDivider()
        Text(stringResource(if (phone.self) R.string.wf_phone_self else R.string.wf_phone_other,
            wfWholeNumber(index + 1), registeredPhoneLabel(phone.id, phone.alias)))
        if (fullDeviceId.matches(phone.id)) {
            WfPhoneFingerprint(R.string.wf_phone_fingerprint, phone.id)
            if (ownId != null && phone.revocableBy(packet, ownId)) {
                val trigger = rememberWfReviewTrigger(selected?.target(packet, ownId, busy) === phone,
                    ready = !busy)
                WfAction(if (phone.self) R.string.wf_phone_revoke_self else R.string.wf_phone_lost,
                    primary = false, enabled = !busy, focusRequester = trigger) {
                    if (!waiting && current === packet && actor == ownId)
                        selected = PhoneReview(packet, ownId, phone)
                }
            } else Text(stringResource(R.string.wf_phone_read_only))
        } else Text(stringResource(R.string.wf_phone_incomplete))
    }
    Text(stringResource(R.string.wf_phone_old_help))
    if (oldPhone != null) key(oldPhone.session) {
        val trigger = rememberWfReviewTrigger(oldPhone.open, ready = !busy)
        WfAction(R.string.wf_phone_approve, busy = busy, primary = false, focusRequester = trigger, onClick = recovery)
    }

    val pending = selected ?: return
    DisposableEffect(pending) { onDispose { pending.cancel() } }
    val phone = pending.target(packet, ownId, busy) ?: return
    val close = { pending.cancel(); selected = null }
    val title = if (phone.self) R.string.wf_phone_revoke_self else R.string.wf_phone_lost
    WfReviewSheet(title, close, fullPage = true, immediate = true, actions = {
        WfAction(R.string.wf_v1f_cancel, primary = false, onClick = wfReviewDismiss(close))
    }) {
        WfPrivateSurface(until = null, dismiss = close) { live, _ ->
            val label = registeredPhoneLabel(phone.id, phone.alias)
            WfFieldValue(R.string.wf_phone_target, label)
            WfPhoneFingerprint(R.string.wf_phone_fingerprint, phone.id)
            Text(stringResource(if (phone.self) R.string.wf_phone_self_impact else R.string.wf_phone_lost_impact))
            Text(stringResource(R.string.wf_phone_impact))
            WfAction(stringResource(R.string.wf_phone_confirm, label), danger = true) {
                if (live() && selected === pending) {
                    val target = pending.take(current, actor, waiting)
                    selected = null
                    if (target != null) revoke(target)
                }
            }
        }
    }
}
