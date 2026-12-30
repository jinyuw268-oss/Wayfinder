package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfRadioOption
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.WfV1Space
import org.wayfinder.remote.p0.ui.v1.rememberWfV1SelectionFeedback
import org.wayfinder.remote.p0.ui.v1.wfOrdinalLabel
import org.wayfinder.remote.p0.ui.v1.wfV1MaintenanceTitle
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

@Composable
private fun ProductChainCombinations(scope: ProductObjectScope, preview: (P3Request) -> Unit) {
    val choices = scope.row.details.chainChoices
    var first by remember { mutableStateOf<String?>(null) }
    val feedback = rememberWfV1SelectionFeedback()
    val entries = choices.map { it.first }.distinct()
    val names = entries.map { it to it }
    Text(stringResource(R.string.wf_object_chain_help))
    WfSectionTitle(R.string.wf_route_first)
    Column(Modifier.selectableGroup(), verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
        for (entry in entries) key(entry) {
            WfRadioOption(wfOrdinalLabel(names, entry, entry), first == entry, Modifier.fillMaxWidth(),
                enabled = !scope.blocked) {
                if (first != entry && !scope.blocked) {
                    first = entry
                    feedback(true)
                }
            }
        }
    }
    val selected = first ?: return
    val exits = productChainExits(choices, selected)
    val lastNames = exits.map { it.id to it.last }
    WfSectionTitle(R.string.wf_route_final)
    Text(pluralStringResource(R.plurals.wf_object_approved_exits, exits.size, wfWholeNumber(exits.size)),
        Modifier.semantics { liveRegion = LiveRegionMode.Polite })
    for (choice in exits) key(choice.id) {
        val request = scope.request(P3Kind.EDIT_CHAIN, choice.id)
        val pair = stringResource(R.string.wf_route_summary,
            wfOrdinalLabel(names, selected, selected), wfOrdinalLabel(lastNames, choice.id, choice.last))
        WfAction(stringResource(R.string.wf_object_preview_pair, pair), enabled = request != null,
            primary = false, disabledReason = if (request == null) stringResource(R.string.wf_object_refresh_required) else null,
        ) { if (first == choice.first) request?.let(preview) }
    }
}

@Composable
internal fun ProductChainControls(scope: ProductObjectScope, preview: (P3Request) -> Unit) {
    val test = P3Kind.TEST_CHAIN in scope.permitted
    val edit = P3Kind.EDIT_CHAIN in scope.permitted
    if (!test && !edit) {
        if (P3Kind.UPDATE_APPROVED_CHAIN !in scope.permitted) Text(stringResource(R.string.wf_object_chain_unavailable))
        return
    }
    val details = scope.row.details
    if (details.hops.size != 2 || details.hops.any { it.isBlank() }) {
        Text(stringResource(R.string.wf_object_chain_missing))
        return
    }
    WfContentCard {
        WfSectionTitle(R.string.wf_object_chain_title)
        if (test) {
            val request = scope.request(P3Kind.TEST_CHAIN, "test")
            WfAction(R.string.wf_object_test_chain, enabled = !scope.blocked && request != null,
                primary = false, busy = scope.busy,
                disabledReason = if (request == null) stringResource(R.string.wf_object_refresh_required) else null,
            ) { request?.let(preview) }
        }
        if (edit) {
            if (details.chainChoices.isEmpty()) Text(stringResource(R.string.wf_object_chain_empty))
            else ProductChoiceSheet(scope, wfV1MaintenanceTitle(P3Kind.EDIT_CHAIN), R.string.wf_object_select_pair,
                details.chainChoices.size > PRODUCT_SEARCH_AFTER, preview) { choose ->
                ProductChainCombinations(scope, choose)
            }
        }
    }
}
