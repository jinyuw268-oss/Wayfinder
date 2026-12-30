package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.*

@StringRes
private fun factorLabel(mode: RecoveryFactorMode): Int = when (mode) {
    RecoveryFactorMode.WEB_KEY -> R.string.wf_recover_web_key
    RecoveryFactorMode.SEPARATE_SIGNER -> R.string.wf_recover_signer
}

@StringRes
private fun reviewLabel(mode: RecoveryMode): Int = when (mode) {
    RecoveryMode.REDEEM -> R.string.wf_recover_review
    RecoveryMode.REISSUE -> R.string.wf_recover_review_reissue
    RecoveryMode.CONFIRM -> R.string.wf_recover_review_saved
}

@StringRes
internal fun wfEmergencyImpact(mode: RecoveryMode): Int = when (mode) {
    RecoveryMode.REDEEM -> R.string.wf_recover_impact
    RecoveryMode.REISSUE -> R.string.wf_recover_reissue_impact
    RecoveryMode.CONFIRM -> R.string.wf_recover_confirm_impact
}

@Composable
private fun WfFactorChoice(chosen: RecoveryFactorMode, select: (RecoveryFactorMode) -> Unit) {
    val signal = rememberWfV1SelectionFeedback()
    Text(stringResource(R.string.wf_recover_factor_help))
    Column(Modifier.selectableGroup()) {
        for (mode in listOf(RecoveryFactorMode.WEB_KEY, RecoveryFactorMode.SEPARATE_SIGNER)) {
            WfRadioOption(stringResource(factorLabel(mode)), mode == chosen, Modifier.fillMaxWidth()) {
                if (mode != chosen) {
                    select(mode)
                    signal(true)
                }
            }
        }
    }
}

@Composable
internal fun WfEmergencyRecovery(
    binding: Binding, phase: RecoveryPhase, live: () -> Boolean,
    recover: (RecoveryMode, String, String, RecoveryFactorMode) -> Unit,
) {
    val afterReceipt = phase == RecoveryPhase.RECOVERED || phase == RecoveryPhase.REISSUED
    var choice by remember(phase) { mutableStateOf(if (afterReceipt) RecoveryMode.CONFIRM else null) }
    val mode = choice
    if (mode == null) {
        Text(stringResource(R.string.wf_recover_intro))
        WfAction(R.string.wf_recover_start, primary = false) { if (live()) choice = RecoveryMode.REDEEM }
        Text(stringResource(R.string.wf_recover_existing))
        WfAction(R.string.wf_recover_saved_route, primary = false) { if (live()) choice = RecoveryMode.CONFIRM }
        WfAction(R.string.wf_recover_reissue, primary = false) { if (live()) choice = RecoveryMode.REISSUE }
    } else key(mode) {
        WfEmergencyEntry(binding, mode, live, recover) { choice = null }
    }
}

@Composable
private fun WfEmergencyEntry(
    binding: Binding, mode: RecoveryMode, live: () -> Boolean,
    recover: (RecoveryMode, String, String, RecoveryFactorMode) -> Unit, back: () -> Unit,
) {
    val input = rememberRecoveryInput()
    var alias by remember { mutableStateOf("") }
    var verified by remember { mutableStateOf(false) }
    var factor by remember { mutableStateOf(RecoveryFactorMode.WEB_KEY) }
    val gate = remember { WfEmergencyGate() }
    var decision by remember { mutableStateOf<WfEmergencyDecision?>(null) }
    DisposableEffect(gate) { onDispose { gate.cancel() } }
    fun clear() {
        gate.cancel()
        input.clearRecoveryInput()
        alias = ""
        decision = null
    }
    val exact = decision
    if (!verified) {
        WfSectionTitle(R.string.wf_recover_destination)
        Text(stringResource(R.string.wf_recover_destination_help))
        WfPrivateValue(R.string.wf_recover_host, binding.origin.rawAuthority, live)
        WfPrivateValue(R.string.wf_recover_pin, binding.pin, live, group = 8)
        WfAction(R.string.wf_recover_verify_destination) { if (live()) verified = true }
        WfAction(R.string.wf_swap_cancel, primary = false, onClick = back)
    } else if (exact == null) {
        WfSectionTitle(reviewLabel(mode))
        Text(stringResource(wfEmergencyImpact(mode)))
        WfFactorChoice(factor) { factor = it }
        if (mode == RecoveryMode.REDEEM) WfRecoveryAlias(alias) { alias = it }
        if (mode != RecoveryMode.REISSUE) {
            val label = if (mode == RecoveryMode.REDEEM) R.string.wf_recover_offline else R.string.wf_recover_reenter
            WfWriteOnlyField(input, true, false, label, maxLength = 43)
        }
        val ready = wfEmergencyReady(mode, alias.trim(), input.text.toString())
        WfAction(reviewLabel(mode), enabled = ready,
            disabledReason = stringResource(if (mode == RecoveryMode.REDEEM) R.string.wf_recover_inputs
                else R.string.wf_recover_saved_input)) {
            if (live()) decision = gate.review(mode, factor, alias.trim(), input.text.toString())
        }
        WfAction(R.string.wf_swap_cancel, primary = false) { clear(); back() }
    } else {
        WfRecoveryReviewHeading()
        WfFieldValue(R.string.wf_recover_factor, stringResource(factorLabel(exact.factor)))
        exact.approval?.let { WfFieldValue(R.string.wf_swap_alias, wfIsolated(it.alias)) }
        Text(stringResource(wfEmergencyImpact(mode)))
        if (mode == RecoveryMode.REDEEM) Text(stringResource(R.string.wf_recover_invalidates))
        val label = when (mode) {
            RecoveryMode.REDEEM -> R.string.wf_recover_confirm
            RecoveryMode.REISSUE -> R.string.wf_recover_confirm_reissue
            RecoveryMode.CONFIRM -> R.string.wf_recover_check_saved
        }
        WfAction(label, danger = mode != RecoveryMode.CONFIRM) {
            val code = input.text.toString()
            if (gate.consume(exact, live(), code)) {
                clear()
                recover(exact.mode, code, exact.approval?.alias.orEmpty(), exact.factor)
            } else clear()
        }
        WfAction(R.string.wf_swap_cancel, primary = false, onClick = ::clear)
    }
}
