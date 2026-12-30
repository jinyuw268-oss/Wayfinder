package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.StagedCredential
import org.wayfinder.remote.p0.stageCurrent

/** An unverified window is never allowed to become valid merely by waiting for the clock. */
@Composable
internal fun WfCredentialReceipt(
    receipt: StagedCredential, source: P2Row?, version: Long?, busy: Boolean,
    name: (String) -> String?, preview: (StagedCredential) -> Unit, dismiss: () -> Unit,
) = key(receipt) {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    if (epoch != null) {
        val expiry = remember(receipt) {
            receipt.expiresAt?.takeIf { stageCurrent(it, Instant.now()) }
        }
        val now = wfReviewTime(expiry)
        val shown = wfCredentialProjection(receipt, source, version, now, name)
        val block = shown.block
        val enabled = !busy && block == null
        val live by rememberUpdatedState(enabled)
        val current by rememberUpdatedState {
            wfCredentialProjection(receipt, source, version, Instant.now(), name)
        }
        Text(stringResource(R.string.wf_stage_unchanged))
        if (block != WfCredentialBlock.SCOPE) {
            WfStagedReference(receipt.reference, receipt.expiresAt, now)
        }
        if (block == null) {
            for ((id, label) in shown.labels) {
                Text(stringResource(R.string.wf_stage_shared, wfOrdinalLabel(shown.labels, id, label)))
            }
            Text(stringResource(R.string.wf_stage_revision, wfWholeNumber(receipt.revision)))
            Text(stringResource(R.string.wf_stage_guarded_note))
        }
        val reason = when (block) {
            WfCredentialBlock.SCOPE -> stringResource(R.string.wf_stage_scope_changed)
            WfCredentialBlock.UNNAMED -> stringResource(R.string.wf_stage_unnamed)
            WfCredentialBlock.UNKNOWN, WfCredentialBlock.EXPIRED -> null // The reference has its own live status.
            null -> if (busy) stringResource(R.string.wf_stage_locked) else null
        }
        WfAction(R.string.wf_stage_plan, enabled = enabled, disabledReason = reason) {
            if (live && foreground.current(epoch) && shown.matches(current())) preview(receipt)
        }
        WfAction(R.string.wf_stage_discard, primary = false, enabled = !busy) {
            if (foreground.current(epoch)) dismiss()
        }
    }
}
