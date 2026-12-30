package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

internal const val PRODUCT_INVITATION_SIZE = 43
private const val MAX_ALIAS_BYTES = 80

internal enum class ProductPairInput { EMPTY, INVALID, EXPIRED, MANUAL, SCANNED }

/** A partial manual entry never falls through to an earlier scan. */
internal fun productPairInput(value: CharSequence, importedUntil: Instant?, now: Instant): ProductPairInput = when {
    value.isNotEmpty() -> if (value.length == PRODUCT_INVITATION_SIZE && validInvitation(value.toString()))
        ProductPairInput.MANUAL else ProductPairInput.INVALID
    importedUntil == null -> ProductPairInput.EMPTY
    importedUntil.isAfter(now) -> ProductPairInput.SCANNED
    else -> ProductPairInput.EXPIRED
}

@Composable
internal fun ProductManualPairing(
    invitation: String, onInvitation: (String) -> Unit, alias: String, onAlias: (String) -> Unit,
    importedUntil: Instant?, busy: Boolean, send: () -> Unit,
) {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch ?: return
    key(epoch, importedUntil) {
        val input = rememberAccessInput(invitation)
        val now = if (importedUntil == null) Instant.now() else productAccessNow(importedUntil)
        val source = productPairInput(input.text, importedUntil, now)
        val valid = source == ProductPairInput.MANUAL || source == ProductPairInput.SCANNED
        val acceptedAlias = validDeviceAlias(alias)
        WfContentCard {
            WfSectionTitle(R.string.wf_access_pair)
            Text(stringResource(R.string.wf_access_trusted))
            if (importedUntil != null && source == ProductPairInput.SCANNED) {
                Text(stringResource(R.string.wf_access_scanned))
                WfV1Remaining(importedUntil, now = now)
            }
            val hint = stringResource(R.string.wf_access_invite_hint, wfWholeNumber(PRODUCT_INVITATION_SIZE))
            ProductAccessSecret(
                input, R.string.wf_access_invitation, PRODUCT_INVITATION_SIZE, !busy,
                if (source == ProductPairInput.INVALID) hint else null,
            )
            if (input.text.isNotEmpty()) {
                WfAction(R.string.wf_access_clear_input, primary = false, busy = busy, onClick = input::eraseAccessInput)
            }
            OutlinedTextField(
                value = alias, onValueChange = { if (it.length <= MAX_ALIAS_BYTES) onAlias(it) }, enabled = !busy,
                singleLine = true, modifier = Modifier.fillMaxWidth(),
                label = { Text(stringResource(R.string.wf_v1f_phone_alias)) },
                isError = alias.isNotEmpty() && !acceptedAlias,
            )
            val reason = when {
                source == ProductPairInput.EMPTY -> hint
                source == ProductPairInput.EXPIRED -> stringResource(R.string.wf_access_expired)
                valid && !acceptedAlias -> stringResource(R.string.wf_access_alias_hint, wfWholeNumber(MAX_ALIAS_BYTES))
                else -> null
            }
            WfAction(R.string.wf_access_apply, valid && acceptedAlias, busy = busy, disabledReason = reason) {
                if (!foreground.current(epoch) || productPairInput(input.text, importedUntil, Instant.now()) != source)
                    return@WfAction
                // Pass the credential only for the synchronous handoff to sendPair.
                // It validates the binding, identity and deadline before starting any request.
                try {
                    onInvitation(input.text.toString())
                    send()
                } finally {
                    input.eraseAccessInput()
                    onInvitation("")
                }
            }
        }
    }
}
