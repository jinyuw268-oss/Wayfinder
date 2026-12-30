package org.wayfinder.remote.p0

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.TrackCredentialDraft
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfV1WaitNotice
import org.wayfinder.remote.p0.ui.v1.flow.WfV1TransactionBanner
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger

@Composable
internal fun MaintenanceDisplay.ObjectControls(
    packet: P2ReadSnapshot, row: P2Row, events: MaintenanceEvents, arm: () -> Unit,
) {
    val item = objects[packet.action to row.id]?.takeIf { it.packet === packet && it.row === row } ?: return
    var expected by remember(packet.action, row.id, packet.revision, item.generation) { mutableStateOf<P3Kind?>(null) }
    fun act(action: ProductObjectIntent) {
        expected = when (action) {
            is ProductObjectIntent.Preview -> action.request.kind
            is ProductObjectIntent.ReviewFeed -> P3Kind.REFRESH_FEED
            is ProductObjectIntent.ReviewSecret -> P3Kind.REPLACE_CREDENTIAL
            else -> null
        }
        events.act(item, action)
    }
    val arrival = current.planArrival(expected, item.same, waiting, canFocus)
    if (expected != null && arrival != PlanArrival.WAIT) SideEffect { expected = null }
    if (previous) Text(stringResource(R.string.wf_host_review_prior_operation))
    TrackCredentialDraft(item.draft, item.track) { act(ProductObjectIntent.DiscardDraft) }
    ProductObjectControls(packet, row, item.grants, blocked, item.generation, item.feed, item.secret, active,
        preview = { act(ProductObjectIntent.Preview(it)) },
        startFeed = { act(ProductObjectIntent.StartFeed(it)) },
        reviewFeed = { act(ProductObjectIntent.ReviewFeed(it)) },
        clearFeed = { act(ProductObjectIntent.ClearFeed) },
        stage = { target, bytes -> act(ProductObjectIntent.Stage(target, bytes)) },
        reviewSecret = { act(ProductObjectIntent.ReviewSecret(it)) },
        clearSecret = { act(ProductObjectIntent.ClearSecret) },
        name = item.name, blockReason = item.block)
    if (item.same) {
        when {
            arrival == PlanArrival.WAIT -> WfV1WaitNotice(true, item.generation, stringResource(R.string.wf_plan_review))
            active -> PlanEntry(events, arm, arrival == PlanArrival.OPEN)
            else -> Text(status)
        }
    }
}

/** An unsubmitted preview can be reopened from its object or settings. Once submitted the
 * fixed transaction bar is the single owner, including while a receipt is unknown. */
@Composable
internal fun MaintenanceDisplay.PlanEntry(events: MaintenanceEvents, arm: () -> Unit, show: Boolean = false) {
    if (current.ref != null) {
        Text(stringResource(R.string.wf_object_receipt_location))
        return
    }
    val reference = current.previewReference() ?: return
    if (!canFocus) return
    key(reference) {
        ReviewPane(events, arm, show) { trigger, open ->
            WfAction(R.string.wf_workspace_show_plan, busy = waiting, focusRequester = trigger, onClick = open)
        }
    }
}

@Composable
internal fun MaintenanceDisplay.TrialNotice(events: MaintenanceEvents, arm: () -> Unit) {
    val operation = current.ref
    if (operation == null) {
        if (stored) StoredMaintenanceReceipt(storedOutcome, queryFailed, available, waiting,
            events.queryStored, events.dismissStored)
        return
    }
    key(operation) {
        ReviewPane(events, arm, show = false) { trigger, open ->
            val label = if (deadline != null)
                R.string.wf_transaction_open_maintenance else R.string.wf_workspace_review_original
            WfV1TransactionBanner(label, deadline, busy = waiting, focusRequester = trigger, openReceipt = open)
        }
    }
}

@Composable
private fun MaintenanceDisplay.ReviewPane(
    events: MaintenanceEvents, arm: () -> Unit, show: Boolean,
    opener: @Composable (FocusRequester, () -> Unit) -> Unit,
) {
    val panel = remember(canFocus) { MaintenancePanel(show && canFocus) }
    DisposableEffect(panel) { onDispose { panel.retire() } }
    val ticket = panel.opening
    val trigger = rememberWfReviewTrigger(ticket != null, allowed = canFocus, ready = !waiting)
    opener(trigger) { if (canFocus) panel.open(waiting) }
    if (ticket == null) return
    key(ticket) {
        val actions = MaintenancePanelActions(panel, ticket)
        DisposableEffect(actions) { onDispose { actions.retire() } }
        P3ConnectedMaintenance(current, waiting, { request ->
            actions.send(waiting) { events.run(request, arm) }
        }, kind == P3Kind.REFRESH_FEED, review, source,
            paused, pausedCheck, name, replacingCredential = kind == P3Kind.REPLACE_CREDENTIAL,
            stagedCredential = credential, inPlaceChain = kind in inPlaceChainActions, chain = chain, blockReason = block,
            reviewedKind = kind, modalClose = { panel.close(ticket) }, canDecide = canDecide, namesVerified = namesVerified,
            dismiss = { actions.send(waiting, events.dismiss) })
    }
}
