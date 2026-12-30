package org.wayfinder.remote.p0.ui.v1

import java.time.Instant
import org.wayfinder.remote.p0.FeedApplication
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.P3Kind
import org.wayfinder.remote.p0.StagedFeedRefresh
import org.wayfinder.remote.p0.allowsProductAction
import org.wayfinder.remote.p0.canReviewAt
import org.wayfinder.remote.p0.consistentApplication

/** The guarded rows and the additional list share the same local numbering. */
internal fun wfFeedImpactNames(feed: StagedFeedRefresh): List<Pair<String, String>> =
    (feed.impact + feed.affected?.items.orEmpty()).distinctBy { it.id }.map { it.id to it.alias }

internal fun wfQuotaFraction(used: Long?, total: Long?): Float? {
    if (used == null || used < 0 || total == null || total <= 0) return null
    return (used.toDouble() / total).coerceIn(0.0, 1.0).toFloat()
}

internal fun wfNextNodeCount(before: Long?, change: StagedFeedRefresh): Long? {
    val removed = change.removed ?: return null
    if (before == null || removed < 0 || removed > before || change.added < 0) return null
    val kept = before - removed
    if (kept > Long.MAX_VALUE - change.added) return null
    return kept + change.added
}

internal fun wfCanShowCandidate(source: P2Row, change: StagedFeedRefresh): Boolean =
    source.id == change.target && source.allowsProductAction(P3Kind.REFRESH_FEED) &&
        change.consistentApplication() && (source.count == null || wfNextNodeCount(source.count, change) != null)

internal enum class WfFeedRisk { IDENTITY, CONSUMERS, ROUTING, MEMBERS, CREDENTIAL }

/** Ordered by impact. The full node counts remain visible in the summary. */
internal fun wfFeedRisks(feed: StagedFeedRefresh): List<WfFeedRisk> = buildList {
    if (feed.removedActive == true || (feed.identityChanged ?: 0) > 0) add(WfFeedRisk.IDENTITY)
    if ((feed.referenced ?: 0) > 0 || (feed.dynamicGroups ?: 0) > 0) add(WfFeedRisk.CONSUMERS)
    if (feed.siteRoutingChanged == true) add(WfFeedRisk.ROUTING)
    if (feed.added > 0 || (feed.removed ?: 0) > 0 || (feed.reordered ?: 0) > 0) add(WfFeedRisk.MEMBERS)
    if (feed.replacesCredential) add(WfFeedRisk.CREDENTIAL)
}

/** This state contains no names, references, credentials or navigation state.
 * The caller scopes it to one receipt and source. Closing a section clears consent. */
internal data class WfFeedReview(
    val open: Set<WfFeedRisk> = emptySet(),
    val checked: Boolean = false,
) {
    fun toggle(section: WfFeedRisk): WfFeedReview =
        WfFeedReview(if (section in open) open - section else open + section)

    fun canCheck(feed: StagedFeedRefresh, now: Instant): Boolean =
        feed.canReviewAt(now) && open.containsAll(wfFeedRisks(feed))

    fun check(feed: StagedFeedRefresh, now: Instant): WfFeedReview =
        copy(checked = canCheck(feed, now))

    fun canPreview(feed: StagedFeedRefresh, now: Instant): Boolean = checked && canCheck(feed, now)
}

/** A credential receipt cannot extend the lifetime of its candidate, or vice versa. */
internal fun wfFeedReviewDeadline(feed: StagedFeedRefresh): Instant? {
    if (feed.application == FeedApplication.LOCAL_ONLY || feed.removedActive == true) return null
    val candidate = feed.observedAt.plusSeconds(120)
    return feed.credentialExpiresAt?.let { minOf(it, candidate) } ?: candidate
}
