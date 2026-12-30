package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ProvideTextStyle
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R

@Composable
internal fun wfOrdinalLabel(names: List<Pair<String, String>>, id: String, value: String): String =
    wfOrdinalLabel(value, wfAliasOrdinal(names, id))

@Composable
internal fun wfOrdinalLabel(value: String, number: Int?): String =
    wfAliasCaption(value, number,
        numbered = { name, ordinal -> stringResource(R.string.wf_route_numbered, name, wfWholeNumber(ordinal)) },
        literal = { name -> stringResource(R.string.wf_route_literal, name) },
    )

@Composable
internal fun wfRowLabel(snapshot: P2ReadSnapshot, row: P2Row): String =
    wfOrdinalLabel(row.alias, snapshot.wfRowOrdinal(row.id))

@Composable
internal fun WfEvidenceBadge(evidence: WfV1Evidence, source: P2Capability, rowId: String, announce: Boolean) {
    val colors = LocalWfV1Palette.current.statusColors(evidence)
    val change = rememberWfItemChange(Triple(source, rowId, announce), evidence, ::wfBadgeChange)
    val badge = Modifier.wfItemArrival(change, evidence.ordinal.toLong())
        .background(colors.background, WfV1Radius.pillShape)
        .padding(horizontal = WfV1Space.actionGap, vertical = WfV1Space.iconGap)
    val icon: @Composable () -> Unit = {
        WfV1Icon(wfV1StatusIcon(wfV1StatusMark(evidence)), colors.foreground, null, size = WfV1Size.statusIcon)
    }
    val label: @Composable () -> Unit = {
        ProvideTextStyle(WfV1Type.caption.copy(color = colors.foreground)) {
            WfReviewStatus(stringResource(wfV1EvidenceLabel(evidence)),
                alert = announce && source == P2Capability.STRICT && change == WfItemChange.WARN)
        }
    }
    if (wfV1StackStatusMark(LocalDensity.current.fontScale)) {
        Column(badge, verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            icon()
            label()
        }
    } else {
        Row(badge, horizontalArrangement = Arrangement.spacedBy(WfV1Space.iconGap),
            verticalAlignment = Alignment.CenterVertically) {
            icon()
            label()
        }
    }
}

@Composable
internal fun wfCompactPath(row: P2Row): String {
    val hops = row.details.hops
    if (hops.isEmpty()) return stringResource(R.string.wf_route_no_path)
    if (hops.size == 1) return wfIsolated(hops.first())
    val template = if (row.details.kind == "pair") R.string.wf_route_pair_summary else R.string.wf_route_summary
    return stringResource(template, wfIsolated(hops.first()), wfIsolated(hops.last()))
}

@Composable
internal fun WfCatalogRow(
    row: P2Row, snapshot: P2ReadSnapshot, now: Instant, live: Boolean, selected: Boolean?,
    quota: (@Composable (P2Row) -> Unit)? = null, open: () -> Unit,
) {
    val palette = LocalWfV1Palette.current
    val page = when (snapshot.action) {
        P2Capability.PROXIES -> WfPage.ROUTES
        P2Capability.STRICT -> WfPage.TERMINALS
        P2Capability.SUBSCRIPTIONS -> WfPage.SUBSCRIPTIONS
        else -> WfPage.HOME
    }
    val current = wfV1Current(snapshot, snapshot.action, live, now) != null && snapshot.at <= now
    val status = wfV1Evidence(row, snapshot.action, snapshot.at, now, current)
    val supporting = when (snapshot.action) {
        P2Capability.PROXIES -> wfV1PassiveLatency(row, snapshot.at, now)?.takeIf { current }
            ?.let { stringResource(R.string.wf_v1_delay, it) } ?: stringResource(R.string.wf_v1_no_latency)
        P2Capability.STRICT -> stringResource(terminalOnlineLabel(row, current))
        P2Capability.SUBSCRIPTIONS -> row.count?.let {
            pluralStringResource(R.plurals.wf_route_member_count, it.toInt(), wfWholeNumber(it))
        }
        else -> null
    }
    val height = if (supporting == null && quota == null) WfV1Size.singleRow else WfV1Size.row
    val tile: @Composable () -> Unit = {
        Box(Modifier.size(WfV1Size.iconTile).background(palette.tint, RoundedCornerShape(WfV1Radius.control)),
            contentAlignment = Alignment.Center) {
            WfV1Icon(wfV1NavigationIcon(page), palette.brandText, null, size = WfV1Size.navigationIcon)
        }
    }
    val summary: @Composable (Modifier) -> Unit = { modifier ->
        Column(modifier, verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            Text(wfRowLabel(snapshot, row), style = WfV1Type.row)
            if (snapshot.action == P2Capability.STRICT) {
                Text(wfCompactPath(row), color = palette.sub, style = WfV1Type.note)
            }
            supporting?.let { Text(it, color = palette.muted, style = WfV1Type.note) }
            if (snapshot.action == P2Capability.SUBSCRIPTIONS) quota?.invoke(row)
        }
    }
    // In a two-pane directory the selected detail owns announcements. An outage has its own notice.
    val badge: @Composable () -> Unit = {
        WfEvidenceBadge(status, snapshot.action, row.id, announce = live && selected != true)
    }
    val isSelected = selected
    val target = Modifier.fillMaxWidth().heightIn(min = height)
        .then(if (selected == true) Modifier.background(palette.tint, RoundedCornerShape(WfV1Radius.control)) else Modifier)
        .semantics(mergeDescendants = true) { if (isSelected != null) this.selected = isSelected }
        .clickable(role = Role.Button, onClick = open)
        .padding(vertical = WfV1Space.actionGap)
    BoxWithConstraints(target) {
        if (LocalDensity.current.fontScale >= 1.3f || maxWidth < 288.dp) {
            Column(verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
                tile()
                summary(Modifier.fillMaxWidth())
                badge()
            }
        } else {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
                tile()
                summary(Modifier.weight(1f))
                badge()
            }
        }
    }
}
