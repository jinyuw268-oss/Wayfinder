package org.wayfinder.remote.p0

import org.json.JSONObject

internal const val FEED_IMPACTS_CAP = "feed.impacts"

internal fun requestFeedImpacts(replacing: Boolean, ready: JSONObject): Boolean =
    !replacing && channelOffers(ready, P3_FEED_CAP, FEED_IMPACTS_CAP)

/** Extra names for review. Only the separate impact and targets fields bind a protected operation. */
internal data class FeedImpactList(val items: List<FeedImpact>, val partial: Boolean) {
    override fun toString() = "[private feed impacts]"
}

private val feedImpactOrder = listOf("terminal", "chain", "group", "dynamicGroup")

internal fun readFeedImpact(item: JSONObject): FeedImpact {
    require(item.keys().asSequence().toSet() == setOf("id", "kind", "alias"))
    val id = item.opt("id")
    val kind = item.opt("kind")
    val alias = item.opt("alias")
    require(id is String && kind is String && alias is String)
    return FeedImpact(id, kind, alias)
}

internal fun readFeedImpactList(item: JSONObject, requested: Boolean): FeedImpactList? {
    require(item.has("affected") == requested)
    if (!requested) return null
    val list = requireNotNull(item.optJSONObject("affected"))
    require(list.keys().asSequence().toSet() == setOf("items", "partial"))
    val partial = list.opt("partial")
    val entries = requireNotNull(list.optJSONArray("items"))
    require(partial is Boolean && entries.length() in 0..32)
    return FeedImpactList(List(entries.length()) { index ->
        readFeedImpact(requireNotNull(entries.optJSONObject(index)))
    }, partial)
}

internal fun FeedImpactList.matches(feed: StagedFeedRefresh): Boolean {
    val references = feed.referenced ?: return false
    val groups = feed.dynamicGroups ?: 0
    if (feed.replacesCredential || items.size > 32 ||
        items.map { it.id }.toSet().size != items.size ||
        items.any { it.kind !in feedImpactOrder || !privateObjectId.matches(it.id) ||
            it.id == feed.target || it.id == "catalog" || !validImpactAlias(it.alias) }) return false
    val order = compareBy<FeedImpact>({ feedImpactOrder.indexOf(it.kind) }, { it.id })
    if (items.zipWithNext().any { (a, b) -> order.compare(a, b) >= 0 }) return false
    val dynamic = items.count { it.kind == "dynamicGroup" }
    val direct = items.size - dynamic
    return dynamic <= groups && direct <= references &&
        partial == (dynamic < groups || direct < references) &&
        (feed.application != FeedApplication.GUARDED || items.containsAll(feed.impact))
}
