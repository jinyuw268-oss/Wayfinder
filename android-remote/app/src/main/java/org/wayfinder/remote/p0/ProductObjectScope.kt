package org.wayfinder.remote.p0

import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.wfAliasMatches

/** Local draft identity excludes measurement times. A fresh read of the same
 * approved choices must not interrupt input just because its clock advanced. */
internal data class ProductObjectDraft(
    val generation: Long, val page: P2Capability, val revision: Long, val target: String,
    val alias: String, val kind: String?, val hops: List<String>, val actions: Set<String>,
    val members: List<ProductMember>, val choices: List<ChainChoice>, val grants: ProductGrants,
) {
    // The write-only field handles a new revision itself. Keep the editor only long enough
    // to clear the private input and explain the reset, never across a new context.
    val credentialContext get() = copy(revision = 0L)

    override fun toString() = "[private object form]"
}

internal class ProductObjectScope(
    val packet: P2ReadSnapshot, val row: P2Row, grants: ProductGrants, generation: Long,
    val busy: Boolean, val active: Boolean, val reason: ProductActionBlock?,
) {
    val valid = packet.productGrants == grants && packet.rows.singleOrNull { it.id == row.id } === row
    val draft = ProductObjectDraft(generation, packet.action, packet.revision, row.id, row.alias,
        row.details.kind, row.details.hops, row.details.actions, row.details.members, row.details.chainChoices, grants)
    val permitted = if (valid) visibleProductActions(grants, packet, row) else emptySet()
    val blocked = busy || active || reason != null
    val subscription = packet.action == P2Capability.SUBSCRIPTIONS
    val replace = valid && if (subscription) canReplaceFeedSecret(grants, packet, row)
        else P3Kind.REPLACE_CREDENTIAL in permitted

    fun request(kind: P3Kind, candidate: String): P3Request? =
        if (kind in permitted) productObjectPreview(packet, row, kind, candidate) else null

    fun feedFor(receipt: StagedFeedRefresh?): StagedFeedRefresh? =
        receipt?.takeIf { P3Kind.REFRESH_FEED in permitted && it.target == row.id &&
            it.matchesSource(packet) && (!it.replacesCredential || replace) }

    fun credentialFor(receipt: StagedCredential?): StagedCredential? =
        receipt?.takeIf { !subscription && replace && it.target == row.id && it.revision == packet.revision }
}

/** A delayed click belongs to exactly one rendered form. The owner rechecks
 * authorization, health evidence and the live snapshot before doing any work. */
internal class ProductObjectDispatch {
    private var current: ProductObjectScope? = null

    fun bind(scope: ProductObjectScope?) {
        current = scope
    }

    fun accepts(scope: ProductObjectScope): Boolean =
        current === scope && scope.valid && !scope.blocked

    fun preview(scope: ProductObjectScope, request: P3Request): Boolean =
        accepts(scope) && request.action == P3Action.PREVIEW &&
            scope.request(request.kind, request.candidate) == request

    fun review(scope: ProductObjectScope, receipt: StagedFeedRefresh, now: Instant): Boolean =
        accepts(scope) && scope.feedFor(receipt) === receipt && receipt.canReviewAt(now)

    fun review(scope: ProductObjectScope, receipt: StagedCredential, now: Instant): Boolean =
        accepts(scope) && scope.credentialFor(receipt) === receipt && receipt.currentFor(scope.packet, now)

    fun stage(scope: ProductObjectScope, target: String, value: ByteArray, send: (String, ByteArray) -> Unit) {
        if (accepts(scope) && scope.replace && target == scope.row.id) send(target, value)
        else value.fill(0)
    }
}

internal fun productMemberRows(members: List<ProductMember>, query: String) =
    members.filter { wfAliasMatches(it.label, query) }

/** Only filter the service-approved pairs. No cross-product, normalization or synthetic choice ID. */
internal fun productChainExits(choices: List<ChainChoice>, first: String?): List<ChainChoice> =
    choices.filter { it.first == first }
