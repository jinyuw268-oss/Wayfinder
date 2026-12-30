package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R

@Composable
private fun WfRouteReferences(
    row: P2Row, snapshot: P2ReadSnapshot, strict: P2ReadSnapshot?, now: Instant, live: Boolean,
) {
    WfSectionTitle(R.string.wf_route_refs)
    val count = row.details.references
    if (count == null) {
        Text(stringResource(R.string.wf_route_refs_unreported), style = WfV1Type.note)
        return
    }
    Text(pluralStringResource(R.plurals.wf_route_refs_total, count.coerceAtMost(Int.MAX_VALUE.toLong()).toInt(),
        wfWholeNumber(count)))
    if (count == 0L) return
    val matches = wfReferringTerminals(row, snapshot, strict, now, live)
    if (matches == null || strict == null) {
        Text(stringResource(R.string.wf_route_refs_unresolved), style = WfV1Type.note)
    } else {
        matches.forEach { Text(wfRowLabel(strict, it)) }
    }
}

@Composable
private fun WfPathNode(role: String, alias: String?, failed: Boolean = false) {
    val palette = LocalWfV1Palette.current
    val value = stringResource(R.string.wf_route_hop, role,
        alias?.let(::wfIsolated) ?: stringResource(R.string.wf_route_missing))
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(WfV1Space.rowGap),
        verticalAlignment = Alignment.CenterVertically) {
        if (failed) {
            WfV1Icon(wfV1StatusIcon(WfV1StatusMark.BLOCK), palette.bad, null)
            Text(stringResource(R.string.wf_route_hop_failed, value), color = palette.bad)
        } else {
            WfV1Icon(wfV1NavigationIcon(WfPage.ROUTES), palette.brandText, null)
            Text(value)
        }
    }
}

@Composable
private fun WfPathSteps(row: P2Row) {
    val details = row.details
    val hops = details.hops
    if (details.kind == "pair") {
        WfSectionTitle(R.string.wf_route_pair)
        WfPathNode(stringResource(R.string.wf_route_primary), hops.getOrNull(0))
        WfPathNode(stringResource(R.string.wf_route_backup), hops.getOrNull(1))
        Text(stringResource(R.string.wf_route_pair_note), style = WfV1Type.note)
        return
    }
    WfSectionTitle(R.string.wf_route_path)
    if (hops.isEmpty()) Text(stringResource(R.string.wf_route_no_path))
    hops.forEachIndexed { index, alias ->
        val title = when {
            hops.size == 1 -> stringResource(R.string.wf_route_fixed)
            index == 0 -> stringResource(R.string.wf_route_first)
            index == hops.lastIndex -> stringResource(R.string.wf_route_final)
            else -> stringResource(R.string.wf_route_intermediate, wfWholeNumber(index + 1))
        }
        WfPathNode(title, alias, details.failedHop == index + 1)
    }
}

@Composable
internal fun WfRouteDetails(
    row: P2Row, snapshot: P2ReadSnapshot, strict: P2ReadSnapshot?, now: Instant, live: Boolean,
) {
    WfPathSteps(row)
    if (snapshot.action == P2Capability.PROXIES) {
        val latency = wfV1PassiveLatency(row, snapshot.at, now)?.takeIf {
            wfV1Current(snapshot, P2Capability.PROXIES, live, now) != null
        }
        WfFieldValue(R.string.wf_route_last_latency, latency?.let {
            stringResource(R.string.wf_route_milliseconds, wfWholeNumber(it))
        } ?: stringResource(R.string.wf_route_no_measurement))
    }
    val stamp = row.details.verifiedAt
    WfFieldValue(R.string.wf_route_last_check,
        if (stamp == null) stringResource(R.string.wf_v1_unknown) else wfTime(stamp))
    Text(stringResource(R.string.wf_route_observed), style = WfV1Type.note)
    if (snapshot.action == P2Capability.PROXIES) WfRouteReferences(row, snapshot, strict, now, live)
}
