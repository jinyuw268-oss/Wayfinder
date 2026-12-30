package org.wayfinder.remote.p0.ui.v1.flow

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.semantics.isTraversalGroup
import androidx.compose.ui.semantics.semantics
import java.time.Instant
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfV1Foreground
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground

/**
 * Only the controller decides whether closing is passive navigation or requires
 * a separate cancellation prompt. The sheet never puts a network action on dismiss.
 */
@Composable
internal fun WfV1PairSheet(
    state: WfPairState, busy: Boolean, close: () -> Unit, send: (WfPairIntent) -> Unit,
) = WfV1PairFlow(state, busy, close, send)

@Composable
internal fun WfV1MaintenanceSheet(
    state: WfMaintenanceState, busy: Boolean, completionEpoch: Long,
    close: () -> Unit, send: (WfMaintenanceIntent) -> Unit,
) = WfV1MaintenanceFlow(state, busy, completionEpoch, close, send)

/** Returning from the background must not replay a tap from the previous session. */
internal fun wfTransactionOpener(
    foreground: WfV1Foreground, busy: Boolean, openReceipt: () -> Unit,
): () -> Unit {
    val epoch = foreground.epoch.takeUnless { busy }
    return { if (foreground.current(epoch)) openReceipt() }
}

/**
 * The host supplies a deadline only for the matching, verified trial. The button
 * opens the original receipt before and after expiry. Only the router decides
 * the outcome. Keep the live countdown separate from the focused button name.
 */
@Composable
internal fun WfV1TransactionBanner(
    @StringRes label: Int,
    deadline: Instant? = null,
    busy: Boolean = false,
    focusRequester: FocusRequester? = null,
    openReceipt: () -> Unit,
) {
    val foreground = rememberWfV1Foreground()
    Column(
        Modifier.fillMaxWidth().semantics { isTraversalGroup = true },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        WfAction(
            label, primary = false, busy = busy, focusRequester = focusRequester,
            onClick = wfTransactionOpener(foreground, busy, openReceipt),
        )
        if (deadline != null) {
            WfV1Remaining(
                deadline, secondsText = R.string.wf_transaction_window,
                expiredText = R.string.wf_transaction_expired,
            )
        }
    }
}
