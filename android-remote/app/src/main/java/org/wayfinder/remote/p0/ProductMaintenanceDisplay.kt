package org.wayfinder.remote.p0

import java.time.Instant

/** Only an authorized, current and unambiguous alias can identify a reviewed object.
 * A chain terminal must come from its own strict inventory, never a matching member id. */
internal fun productReviewNames(
    pages: Map<P2Capability, P2ReadSnapshot>, allowed: Set<P2Capability>, grants: ProductGrants,
    revision: Long?, now: Instant, chain: ProductChainReview? = null,
): (String) -> String? {
    val packets = pages.mapNotNull { (type, view) ->
        view.takeIf { type in allowed && type == it.action && type in maintenanceCatalogs &&
            it.productGrants == grants && it.revision == revision && it.at <= now && it.at >= now.minusSeconds(300) }
    }
    return lookup@{ id ->
        val sources = when {
            chain == null -> packets
            chain.revision != revision -> return@lookup null
            id in chain.terminals -> packets.filter { it.action == P2Capability.STRICT }
            id == chain.target -> packets.filter { it.action == P2Capability.PROXIES }
            else -> return@lookup null
        }
        val rows = sources.flatMap { it.rows }.filter { it.id == id }
        if ((chain != null || rows.isNotEmpty()) && rows.size != 1) return@lookup null
        if (rows.isEmpty() && sources.flatMap { it.rows }.flatMap { it.details.members }
                .filter { it.id == id }.map { it.label }.distinct().size != 1) return@lookup null
        productObjectName(sources, id)?.takeUnless { it.isBlank() || it == id }
    }
}

internal val maintenanceCatalogs = setOf(P2Capability.PROXIES, P2Capability.STRICT, P2Capability.SUBSCRIPTIONS)

internal class ObjectDisplay(
    val packet: P2ReadSnapshot, val row: P2Row, val grants: ProductGrants, val generation: Long,
    val same: Boolean, val feed: StagedFeedRefresh?, val secret: StagedCredential?,
    val draft: Any?, val track: Boolean, val block: ProductActionBlock?, val name: (String) -> String?,
)

internal class MaintenanceDisplay(
    val current: P3ConnectedState, val kind: P3Kind?, val deadline: Instant?, val active: Boolean, val waiting: Boolean,
    val blocked: Boolean, val previous: Boolean, val canFocus: Boolean, val canDecide: Boolean,
    val review: StagedFeedRefresh?, val source: String?, val credential: StagedCredential?,
    val paused: Boolean, val pausedCheck: ProductPausedCheck?, val chain: ProductChainReview?,
    val name: (String) -> String?, val namesVerified: Boolean, val block: ProductActionBlock?,
    val status: String, val stored: Boolean, val storedOutcome: P3Outcome?, val queryFailed: Boolean,
    val available: Boolean, val objects: Map<Pair<P2Capability, String>, ObjectDisplay>,
)

internal sealed interface ProductObjectIntent {
    class Preview(val request: P3Request) : ProductObjectIntent
    class StartFeed(val target: String) : ProductObjectIntent
    class ReviewFeed(val receipt: StagedFeedRefresh) : ProductObjectIntent
    data object ClearFeed : ProductObjectIntent
    class Stage(val target: String, val bytes: ByteArray) : ProductObjectIntent
    class ReviewSecret(val receipt: StagedCredential) : ProductObjectIntent
    data object ClearSecret : ProductObjectIntent
    data object DiscardDraft : ProductObjectIntent
}

internal class MaintenanceEvents(
    val act: (ObjectDisplay, ProductObjectIntent) -> Unit, val run: (P3Request, () -> Unit) -> Unit,
    val dismiss: () -> Unit, val queryStored: () -> Unit, val dismissStored: () -> Unit,
)
