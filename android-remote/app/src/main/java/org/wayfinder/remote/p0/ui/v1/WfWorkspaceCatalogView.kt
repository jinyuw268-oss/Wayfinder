package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R

/** Owned only by the authorized composition. No saved-state restore across a lock or account change. */
internal class WfWorkspacePositions {
    private val catalogs = WfPage.entries.associateWith { LazyListState() }
    private val sections = mutableMapOf<Pair<WfPage, WfPanel>, ScrollState>()
    private var focusGeneration = -1L
    fun list(page: WfPage) = catalogs.getValue(page)
    fun section(destination: WfDestination) =
        sections.getOrPut(destination.page to destination.panel) { ScrollState(0) }

    fun requestOnce(generation: Long, focus: FocusRequester) {
        if (generation == focusGeneration) return
        focus.requestFocus()
        focusGeneration = generation
    }
}

@Composable
internal fun WfCatalogPane(
    nav: WfWorkspaceNavigation, catalog: WfWorkspaceCatalog, rows: List<P2Row>,
    positions: WfWorkspacePositions, selected: String?, disconnected: Boolean, offered: Boolean,
    wideFont: Boolean, modifier: Modifier, prefix: @Composable () -> Unit, footer: @Composable () -> Unit,
    strictDetail: (@Composable (P2Row, P2ReadSnapshot) -> Unit)?,
    onOptions: (WfWorkspaceNavigation) -> Unit, onTarget: (String) -> Unit, open: (P2Row) -> Unit,
) {
    val page = nav.page
    val packet = catalog.page(page)
    val options = nav.current
    val live = catalog.live
    val now = catalog.now
    WfV1ObjectList(rows, positions.list(page), modifier, header = {
        prefix()
        if (page == WfPage.ROUTES) {
            val strict = catalog.strict
            WfRouteTargetPicker(strict, nav.targetId, now, live, onTarget)
            val target = wfRouteTarget(strict, nav.targetId, now, live)
            if (target != null && strict != null && live) strictDetail?.invoke(target, strict)
            Text(stringResource(R.string.wf_v1_endpoint), color = LocalWfV1Palette.current.muted)
        }
        val empty = wfV1ListEmpty(packet, disconnected, offered)
        if (empty != null) {
            WfContentCard {
                WfSectionTitle(when (empty) {
                    WfV1ListEmpty.UNAVAILABLE -> R.string.wf_v1_list_read_unavailable
                    WfV1ListEmpty.VERIFIED_EMPTY -> R.string.wf_v1_no_objects
                    else -> R.string.wf_v1_not_loaded
                })
                val reason = when (empty) {
                    WfV1ListEmpty.UNAVAILABLE -> R.string.wf_v1_list_read_unavailable_explain
                    WfV1ListEmpty.VERIFIED_EMPTY -> R.string.wf_v1_no_objects_explain
                    else -> null
                }
                if (reason != null) Text(stringResource(reason), color = LocalWfV1Palette.current.muted)
            }
        } else if (packet != null) {
            if (page == WfPage.TERMINALS) {
                if (live) wfV1VerifiedCount(packet, now)?.let { (verified, total) ->
                    Text(stringResource(R.string.wf_workspace_terminal_counts, wfWholeNumber(total),
                        wfWholeNumber(verified), wfWholeNumber(total - verified)))
                }
                WfFilters(options.filter, { onOptions(nav.filter(it)) }, wideFont)
            }
            if (packet.rows.size > 8 || options.query.isNotEmpty()) {
                OutlinedTextField(value = options.query, onValueChange = { onOptions(nav.search(it)) },
                    modifier = Modifier.fillMaxWidth(),
                    label = { Text(stringResource(R.string.wf_workspace_search)) }, singleLine = true)
            }
            if (rows.isEmpty()) WfContentCard {
                Text(stringResource(R.string.wf_v1_no_results))
                WfAction(R.string.wf_v1_clear_filter, primary = false) { onOptions(nav.resetList()) }
            }
        }
    }, footer = footer) { row ->
        if (packet != null) WfCatalogEntry(nav, positions, row, packet, now, live,
            selected?.let { it == row.id }) { open(row) }
    }
}

/** The same row and return-focus rule apply to the home shortcut and the long directory. */
@Composable
internal fun WfCatalogEntry(
    nav: WfWorkspaceNavigation, positions: WfWorkspacePositions, row: P2Row, packet: P2ReadSnapshot,
    now: Instant, live: Boolean, selected: Boolean?, open: () -> Unit,
) {
    val focus = remember(row.id) { FocusRequester() }
    Box(Modifier.focusRequester(focus)) {
        val quota: (@Composable (P2Row) -> Unit)? =
            if (packet.action == P2Capability.SUBSCRIPTIONS) { item -> WfFeedQuota(item) } else null
        WfCatalogRow(row, packet, now, live, selected, quota, open)
    }
    if (nav.returnFocus == row.id) LaunchedEffect(nav.generation, row.id) {
        withFrameNanos { }
        positions.requestOnce(nav.generation, focus)
    }
}
