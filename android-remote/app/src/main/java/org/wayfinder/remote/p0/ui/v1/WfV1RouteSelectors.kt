package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.ProductStrictCatalogRequest
import org.wayfinder.remote.p0.ProductStrictCatalogResult
import org.wayfinder.remote.p0.ProductStrictChoice
import org.wayfinder.remote.p0.R

private const val SHOW_SEARCH_ABOVE = 8

@Composable
private fun WfAliasSearch(
    @StringRes label: Int, count: Int, query: String, change: (String) -> Unit,
) {
    if (count <= SHOW_SEARCH_ABOVE && query.isEmpty()) return
    OutlinedTextField(
        value = query, onValueChange = { if (it.length <= 120) change(it) }, modifier = Modifier.fillMaxWidth(),
        label = { Text(stringResource(label)) }, singleLine = true,
    )
    if (query.isNotEmpty()) WfAction(R.string.wf_route_search_reset, primary = false) { change("") }
}

@Composable
private fun WfTargetChoices(
    strict: P2ReadSnapshot, selectedId: String?, now: Instant, close: () -> Unit, choose: (String) -> Unit,
) {
    var query by remember(strict.revision) { mutableStateOf("") }
    val rows = strict.rows.filter { wfAliasMatches(it.alias, query) }
    WfReviewSheet(R.string.wf_route_select, close, fullPage = strict.rows.size > SHOW_SEARCH_ABOVE,
        actions = { WfAction(R.string.wf_route_close, primary = false, onClick = wfReviewDismiss(close)) },
    ) {
        WfAliasSearch(R.string.wf_route_search_targets, strict.rows.size, query) { query = it }
        if (rows.isEmpty()) Text(stringResource(R.string.wf_route_search_empty))
        rows.forEach { row ->
            key(row.id) {
                WfCatalogRow(row, strict, now, live = true, selected = row.id == selectedId) {
                    close()
                    if (row.id != selectedId) choose(row.id)
                }
            }
        }
    }
}

@Composable
internal fun WfRouteTargetPicker(
    strict: P2ReadSnapshot?, selectedId: String?, now: Instant, live: Boolean, choose: (String) -> Unit,
) {
    val current = wfV1Current(strict, P2Capability.STRICT, live, now)?.takeIf { it.at <= now }
    val target = wfRouteTarget(current, selectedId, now, live)
    var selecting by remember(current?.revision, selectedId) { mutableStateOf(false) }
    WfContentCard {
        WfSectionTitle(R.string.wf_route_target)
        when {
            current == null -> Text(stringResource(R.string.wf_route_pending))
            current.rows.isEmpty() -> Text(stringResource(R.string.wf_route_no_terminals))
            target == null && selectedId != null -> Text(stringResource(R.string.wf_route_gone))
            target != null -> {
                Text(wfRowLabel(current, target), style = WfV1Type.row)
                Text(wfCompactPath(target), style = WfV1Type.note)
                when {
                    target.state == "paused" -> Text(stringResource(R.string.wf_route_paused))
                    target.details.kind == "pair" -> Text(stringResource(R.string.wf_route_local_pair))
                }
            }
        }
        if (current != null && current.rows.isNotEmpty() && (current.rows.size > 1 || target == null)) {
            val trigger = rememberWfReviewTrigger(selecting)
            WfAction(if (target == null) R.string.wf_route_select else R.string.wf_route_reselect,
                primary = false, focusRequester = trigger) { selecting = true }
            if (selecting) WfTargetChoices(current, selectedId, now, { selecting = false }, choose)
        }
    }
}

@Composable
private fun WfExitRows(
    rows: List<ProductStrictChoice>, names: List<Pair<String, String>>, busy: Boolean, preview: (ProductStrictChoice) -> Unit,
) {
    rows.forEach { entry ->
        key(entry.id) {
            val name = wfOrdinalLabel(names, entry.id, entry.label)
            WfAction(stringResource(R.string.wf_route_preview, name), primary = false, busy = busy) { preview(entry) }
        }
    }
}

@Composable
internal fun WfStrictChoices(
    targetLabel: String, options: ProductStrictCatalogResult, busy: Boolean, canWrite: Boolean,
    preview: (ProductStrictChoice) -> Unit,
) {
    if (!options.validFor(ProductStrictCatalogRequest(options.target, options.revision))) {
        Text(stringResource(R.string.wf_route_approval_changed))
        return
    }
    var query by remember(options.target, options.revision) { mutableStateOf("") }
    val names = wfExitNames(options)
    val shown = wfExitGroups(options, canWrite, query)
    WfContentCard {
        WfFieldValue(R.string.wf_route_target, targetLabel)
        WfSectionTitle(R.string.wf_route_current)
        val active = options.activeLabel
        Text(if (active == null) stringResource(R.string.wf_route_missing)
            else wfOrdinalLabel(names, options.active, active), style = WfV1Type.row)
        Text(stringResource(if (canWrite) R.string.wf_route_preview_scope else R.string.wf_route_preview_only),
            style = WfV1Type.note)
        if (names.any { wfAliasOrdinal(names, it.first) != null }) {
            Text(stringResource(R.string.wf_route_alias_note), style = WfV1Type.note)
        }
        WfAliasSearch(R.string.wf_route_search_choices, options.choices.size, query) { query = it }
        HorizontalDivider(color = LocalWfV1Palette.current.line)
        if (shown.approved.isNotEmpty()) {
            WfSectionTitle(R.string.wf_route_approved)
            WfExitRows(shown.approved, names, busy, preview)
        }
        if (shown.previewOnly.isNotEmpty()) {
            WfSectionTitle(R.string.wf_route_limited)
            Text(stringResource(R.string.wf_route_limited_note), style = WfV1Type.note)
            WfExitRows(shown.previewOnly, names, busy, preview)
        }
        if (shown.approved.isEmpty() && shown.previewOnly.isEmpty()) {
            Text(stringResource(R.string.wf_route_search_empty))
        }
    }
}
