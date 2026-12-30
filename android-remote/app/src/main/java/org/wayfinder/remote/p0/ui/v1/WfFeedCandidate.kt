package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import java.time.Instant
import org.wayfinder.remote.p0.DynamicGroupImpact
import org.wayfinder.remote.p0.FeedApplication
import org.wayfinder.remote.p0.FeedImpact
import org.wayfinder.remote.p0.GuardedFeedImpact
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.StagedFeedRefresh
import org.wayfinder.remote.p0.canReviewAt

@Composable
private fun FeedCounts(feed: StagedFeedRefresh) {
    val palette = LocalWfV1Palette.current
    val unknown = stringResource(R.string.wf_feed_pending)
    if (feed.removedActive == true) Text(stringResource(R.string.wf_feed_active_removed), color = palette.bad)
    if ((feed.identityChanged ?: 0) > 0) Text(
        stringResource(R.string.wf_feed_identity_warning, wfWholeNumber(requireNotNull(feed.identityChanged))),
        color = palette.warn,
    )
    Text(stringResource(R.string.wf_feed_deltas, wfWholeNumber(feed.added),
        feed.removed?.let { wfWholeNumber(it) } ?: unknown,
        feed.reordered?.let { wfWholeNumber(it) } ?: unknown))
    Text(stringResource(R.string.wf_feed_risk_counts,
        feed.identityChanged?.let { wfWholeNumber(it) } ?: unknown,
        feed.referenced?.let { wfWholeNumber(it) } ?: unknown))
}

@Composable
internal fun WfFeedImpactRow(row: FeedImpact, names: List<Pair<String, String>>) {
    val kind = when (row.kind) {
        "terminal" -> R.string.wf_feed_terminal
        "chain" -> R.string.wf_feed_chain
        "group" -> R.string.wf_feed_group
        "dynamicGroup" -> R.string.wf_feed_dynamic
        else -> return
    }
    Text(stringResource(R.string.wf_feed_visible_item, stringResource(kind), wfOrdinalLabel(names, row.id, row.alias)),
        style = MaterialTheme.typography.bodyMedium)
}

@Composable
private fun FeedConsumers(feed: StagedFeedRefresh) {
    val names = wfFeedImpactNames(feed)
    if (feed.application == FeedApplication.GUARDED) GuardedFeedImpact(feed, names)
    else if ((feed.referenced ?: 0) > 0) Text(stringResource(R.string.wf_feed_local_reference))
    DynamicGroupImpact(feed)
    val visible = feed.affected
    if (visible == null) {
        if (feed.application != FeedApplication.GUARDED || feed.dynamicGroups != null) {
            Text(stringResource(R.string.wf_feed_list_unknown))
        }
        return
    }
    if (visible.partial) Text(
        stringResource(R.string.wf_feed_partial, wfWholeNumber(visible.items.size)),
        color = LocalWfV1Palette.current.warn,
    )
    for (item in visible.items) if (item !in feed.impact) WfFeedImpactRow(item, names)
}

@Composable
private fun FeedRiskBody(risk: WfFeedRisk, feed: StagedFeedRefresh) {
    when (risk) {
        WfFeedRisk.IDENTITY -> Text(stringResource(R.string.wf_feed_identity_detail))
        WfFeedRisk.CONSUMERS -> FeedConsumers(feed)
        WfFeedRisk.ROUTING -> Text(stringResource(R.string.wf_feed_site_change))
        WfFeedRisk.MEMBERS -> Text(stringResource(R.string.wf_feed_member_detail))
        WfFeedRisk.CREDENTIAL -> Text(stringResource(R.string.wf_stage_feed_only))
    }
}

private fun riskTitle(risk: WfFeedRisk): Int = when (risk) {
    WfFeedRisk.IDENTITY -> R.string.wf_feed_risk_identity
    WfFeedRisk.CONSUMERS -> R.string.wf_feed_risk_consumers
    WfFeedRisk.ROUTING -> R.string.wf_feed_risk_routing
    WfFeedRisk.MEMBERS -> R.string.wf_feed_risk_members
    WfFeedRisk.CREDENTIAL -> R.string.wf_feed_risk_credential
}

/** Always show the full authorized review again at the signing step. */
@Composable
internal fun WfFeedReviewSummary(feed: StagedFeedRefresh) {
    FeedCounts(feed)
    for (risk in wfFeedRisks(feed)) FeedRiskBody(risk, feed)
}

@Composable
internal fun WfFeedCandidate(
    feed: StagedFeedRefresh, source: P2Row, busy: Boolean,
    preview: (StagedFeedRefresh) -> Unit, dismiss: () -> Unit,
) {
    if (!wfCanShowCandidate(source, feed)) {
        Text(stringResource(R.string.wf_feed_incomplete), color = LocalWfV1Palette.current.warn,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        WfAction(R.string.wf_stage_discard, primary = false, enabled = !busy, onClick = dismiss)
        return
    }
    var review by remember(source, feed) { mutableStateOf(WfFeedReview()) }
    val deadline = wfFeedReviewDeadline(feed)
    val now = wfReviewTime(deadline)
    WfSectionTitle(R.string.wf_feed_candidate)
    Text(stringResource(R.string.wf_stage_feed_source, wfIsolated(source.alias)))
    Text(stringResource(R.string.wf_feed_observed, wfTime(feed.observedAt)))
    Text(if (feed.lastSuccess == null) stringResource(R.string.wf_feed_no_success)
        else stringResource(R.string.wf_feed_previous, wfTime(feed.lastSuccess)))
    if (feed.replacesCredential) WfStagedReference(feed.reference, feed.credentialExpiresAt, now)
    val next = wfNextNodeCount(source.count, feed)
    if (source.count != null && next != null) Text(stringResource(
        R.string.wf_feed_node_delta, wfWholeNumber(source.count), wfWholeNumber(next),
    )) else Text(stringResource(R.string.wf_feed_node_counts_unknown))
    FeedCounts(feed)
    val risks = wfFeedRisks(feed)
    for (risk in risks) {
        val expanded = risk in review.open
        val label = stringResource(if (expanded) R.string.wf_feed_collapse else R.string.wf_feed_expand,
            stringResource(riskTitle(risk)))
        WfAction(label, primary = false, enabled = !busy) { review = review.toggle(risk) }
        if (expanded) FeedRiskBody(risk, feed)
    }
    val blocked = when {
        feed.removedActive == true || feed.application == FeedApplication.LOCAL_ONLY -> R.string.wf_feed_local
        !feed.canReviewAt(now) -> R.string.wf_stage_refresh_expired
        else -> null
    }
    if (blocked != null) {
        Text(stringResource(blocked), color = LocalWfV1Palette.current.warn,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
    } else if (!review.checked) {
        WfAction(R.string.wf_feed_reviewed, primary = false, enabled = !busy && review.canCheck(feed, now),
            disabledReason = if (!busy) stringResource(R.string.wf_feed_open_all) else null) {
            review = review.check(feed, maxOf(now, Instant.now()))
        }
    } else {
        WfAction(R.string.wf_feed_preview, enabled = !busy && review.canPreview(feed, now)) {
            if (review.canPreview(feed, maxOf(now, Instant.now()))) preview(feed)
        }
    }
    WfAction(R.string.wf_stage_discard, primary = false, enabled = !busy, onClick = dismiss)
}
