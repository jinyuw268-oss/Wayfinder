package org.wayfinder.remote.p0

import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfStrictOrdinals
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteLabels
import org.wayfinder.remote.p0.ui.v1.wfStrictOrdinals

/** The display name of an object the phone has read: a row alias first, then a member label. */
internal fun productObjectName(views: Collection<P2ReadSnapshot>, id: String): String? =
    views.firstNotNullOfOrNull { view -> view.rows.firstOrNull { it.id == id }?.alias }
        ?: views.firstNotNullOfOrNull { view ->
            view.rows.firstNotNullOfOrNull { row -> row.details.members.firstOrNull { it.id == id }?.label }
        }

// Home displays only these three catalogs. Each read still negotiates its own signed session.
internal val productHomeCatalogs = listOf(P2Capability.OVERVIEW, P2Capability.HEALTH, P2Capability.STRICT)

/**
 * Events contain only the base projection. Never merge a new event with cached
 * grants or measurements. Read the same catalog again under its own authority.
 * A validated heartbeat can refresh metrics even when the base rows did not change.
 */
internal fun readProductWatch(
    action: P2Capability, event: P2ReadSnapshot?, previous: P2ReadSnapshot?,
    authority: ProductAuthorityLease, elapsed: () -> Long, current: () -> Boolean,
    fetch: () -> P2ReadSnapshot,
): P2ReadSnapshot? {
    if (event == null && action != P2Capability.OVERVIEW && action != P2Capability.HEALTH) return null
    require(authority.grants.snapshotDetails && authority.capabilities.has(P2Capability.EVENTS) &&
        authority.capabilities.has(action) && (event == null || event.action == action))
    fun checkLease() = check(current() && authority.valid(elapsed()))
    checkLease()
    val packet = fetch()
    checkLease()
    if (packet.action != action || packet.productGrants != authority.grants)
        throw LoginFailure(FailureLabel.CAPABILITY_CHANGED, FailureKind.UNSUPPORTED)
    for (prior in listOfNotNull(previous, event)) {
        require(prior.action == action && packet.revision >= prior.revision && packet.at >= prior.at)
    }
    return packet
}

internal fun readProductHome(
    authority: ProductAuthorityLease, elapsed: () -> Long, current: () -> Boolean,
    fetch: (P2Capability) -> P2ReadSnapshot,
): Map<P2Capability, P2ReadSnapshot> {
    val actions = productHomeCatalogs.filter(authority.capabilities::has)
    require(actions.isNotEmpty())
    fun checkLease() = check(current() && authority.valid(elapsed()))
    val result = linkedMapOf<P2Capability, P2ReadSnapshot>()
    for (action in actions) {
        checkLease()
        val packet = fetch(action)
        checkLease()
        require(packet.action == action && packet.productGrants == authority.grants)
        result[action] = packet
    }
    return result
}

/** A signed preview is the only source of the reviewed choices. Never persist display labels. */
internal class ProductStrictReview private constructor(
    private val binding: Binding, private val preview: ProductWriteReply.Preview,
    private val hops: List<String>, val labels: ProductStrictWriteLabels, val ordinals: WfStrictOrdinals,
) {
    fun matches(operation: ProductStrictOperation) = binding == operation.binding && preview === operation.preview
    fun sameRevision(packet: P2ReadSnapshot) = packet.revision == preview.revision

    fun matches(row: P2Row) = row.id == preview.target && row.alias == labels.target &&
        row.details.kind == (if (preview.hops == 2) "chain" else "node") && row.details.hops == hops

    companion object {
        fun from(binding: Binding, preview: ProductWriteReply.Preview, packet: P2ReadSnapshot,
            catalog: ProductStrictCatalogResult): ProductStrictReview? {
            if (packet.action != P2Capability.STRICT || packet.revision != preview.revision ||
                !packet.productGrants.strictWrite) return null
            val row = packet.rows.singleOrNull { it.id == preview.target } ?: return null
            val checked = row.lastChecked ?: return null
            if (row.currentGuards(checked, checked)?.intact != true || row.state !in setOf("ready", "blocked") ||
                !catalog.validFor(ProductStrictCatalogRequest(preview.target, preview.revision)) ||
                catalog.requiredHops != preview.hops || catalog.active != preview.before ||
                preview.after !in catalog.writableChoices ||
                row.details.hops.isNotEmpty() && row.details.hops.size != preview.hops) return null
            val labels = ProductStrictWriteLabels(row.alias, catalog.activeLabel,
                catalog.choices.singleOrNull { it.id == preview.after }?.label)
            if (!labels.complete) return null
            return ProductStrictReview(binding, preview, row.details.hops.toList(), labels,
                wfStrictOrdinals(packet, catalog, preview.after)).takeIf { it.matches(row) }
        }
    }
}

/** Bound to the signed status for the original selection and an independent, current terminal read. */
internal class ProductStrictTrialRead private constructor(
    private val review: ProductStrictReview, private val receipt: ProductWriteReply.Receipt,
    private val at: Instant, val checked: Instant, val blocked: Boolean,
) {
    fun matches(operation: ProductStrictOperation, now: Instant) = operation.review === review &&
        review.matches(operation) && operation.receipt === receipt && operation.pendingTrial(now) &&
        productObservationFresh(checked, at, now)

    fun sameDecision(previous: ProductStrictTrialRead) = review === previous.review && receipt == previous.receipt &&
        blocked == previous.blocked && at >= previous.at && checked >= previous.checked

    fun holdsOn(packet: P2ReadSnapshot?): Boolean {
        if (packet == null || packet.action != P2Capability.STRICT || !packet.productGrants.strictWrite ||
            !packet.productGrants.offersEvidence(packet.action, "catalog") || !review.sameRevision(packet)) return false
        if (packet.at < at) return true
        val row = packet.rows.singleOrNull(review::matches) ?: return false
        return packet.protectedTerminal(row, packet.at) && row.details.failedHop == null &&
            row.lastChecked != null && row.lastChecked >= checked &&
            row.state == (if (blocked) "blocked" else "ready")
    }

    companion object {
        /** A trial holds the terminal blocked. Asking for a new writable catalog during the hold is invalid. */
        fun refresh(
            operation: ProductStrictOperation, binding: Binding, grants: ProductGrants, current: () -> Boolean,
            now: () -> Instant, status: (ProductWriteCommand) -> ProductWriteReply, read: () -> P2ReadSnapshot,
        ): ProductStrictOperation? {
            if (binding != operation.binding || !operation.trialRequested || !grants.strictWrite ||
                operation.review?.matches(operation) == false || !current()) return null
            val query = operation.command(ProductWriteStep.STATUS, now()) ?: return null
            val fresh = status(query) as? ProductWriteReply.Receipt ?: return null
            val settled = operation.accept(fresh)
            if (!current() || settled === operation) return null
            val review = settled.review ?: return settled
            if (!settled.pendingTrial(now()) || !review.matches(settled) || !grants.snapshotDetails ||
                !grants.strictCatalog || !grants.strictPreview) return settled
            val packet = runCatching { read() }.getOrNull()
            if (!current()) return null
            val time = now()
            if (packet == null || !settled.pendingTrial(time) || packet.action != P2Capability.STRICT ||
                packet.productGrants != grants || !review.sameRevision(packet) ||
                packet.at < fresh.at || packet.at.isAfter(time)) return settled
            val row = packet.rows.singleOrNull { it.id == settled.preview.target } ?: return settled
            val checked = row.lastChecked ?: return settled
            if (!review.matches(row) || !packet.protectedTerminal(row, time) ||
                row.state !in setOf("ready", "blocked") || row.details.failedHop != null) return settled
            return settled.copy(trialRead = ProductStrictTrialRead(review, fresh, packet.at, checked, row.state == "blocked"))
        }
    }
}
