package org.wayfinder.remote.p0.ui.v1

import androidx.compose.ui.platform.LocalResources
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.P3Kind
import org.wayfinder.remote.p0.P3Object
import org.wayfinder.remote.p0.ProductChainReview
import org.wayfinder.remote.p0.ProductPausedCheck
import org.wayfinder.remote.p0.R

@Composable
private fun planName(names: List<Pair<String, String>>, id: String): String {
    val label = names.singleOrNull { it.first == id }?.second
    return if (label == null) stringResource(R.string.wf_plan_unknown_object)
    else wfOrdinalLabel(names, id, label)
}

@Composable
internal fun WfPlanRow(row: P3Object, kind: P3Kind, names: List<Pair<String, String>>) {
    val resources = LocalResources.current
    val old = planName(names, row.old)
    val next = planName(names, row.next)
    val change = wfPlanChange(row, kind, { if (it == row.old) old else next }) { id, args ->
        resources.getString(id, *args)
    }
    Text(stringResource(R.string.wf_plan_object, planName(names, row.id), wfWholeNumber(row.revision)), style = WfV1Type.row)
    Text(change)
    if (row.guarded) Text(pluralStringResource(R.plurals.wf_plan_hop_count, row.hops, wfWholeNumber(row.hops)))
}

@Composable
internal fun WfChainReview(chain: ProductChainReview?, pending: Boolean, name: (String) -> String?) {
    if (chain == null) {
        Text(stringResource(R.string.wf_plan_chain_missing))
        return
    }
    WfSectionTitle(wfPlanTitle(chain.kind))
    Text(stringResource(R.string.wf_plan_object, wfIsolated(chain.alias), wfWholeNumber(chain.revision)))
    Text(stringResource(R.string.wf_plan_current, chain.hops.joinToString(stringResource(R.string.wf_plan_hop_separator), transform = ::wfIsolated)))
    val choice = chain.choice
    if (choice == null) Text(stringResource(R.string.wf_plan_test_both))
    else {
        WfFieldValue(R.string.wf_plan_candidate_first, wfIsolated(choice.first))
        WfFieldValue(R.string.wf_plan_candidate_last, wfIsolated(choice.last))
    }
    Text(pluralStringResource(R.plurals.wf_plan_devices, chain.terminals.size, wfWholeNumber(chain.terminals.size)))
    val terminals = chain.terminals.mapNotNull { id -> name(id)?.let { id to it } }
    chain.terminals.forEach { id ->
        val label = terminals.singleOrNull { it.first == id }?.second
        if (label == null) Text(stringResource(R.string.wf_plan_unknown_terminal))
        else Text(wfOrdinalLabel(terminals, id, label))
    }
    if (pending) Text(stringResource(R.string.wf_plan_chain_pending))
}

@Composable
internal fun WfPausedReview(check: ProductPausedCheck?) {
    WfSectionTitle(R.string.wf_plan_check_paused)
    if (check == null) {
        Text(stringResource(R.string.wf_plan_no_pause_evidence))
        return
    }
    WfFieldValue(R.string.wf_plan_terminal, wfIsolated(check.alias))
    WfFieldValue(R.string.wf_plan_check_path, check.hops.joinToString(stringResource(R.string.wf_plan_hop_separator), transform = ::wfIsolated))
    Text(stringResource(R.string.wf_plan_pause_notice))
}
