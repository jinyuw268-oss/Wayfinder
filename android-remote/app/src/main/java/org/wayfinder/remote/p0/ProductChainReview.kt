package org.wayfinder.remote.p0

internal val inPlaceChainActions = setOf(P3Kind.TEST_CHAIN, P3Kind.EDIT_CHAIN)

/** One approved chain and its directly affected terminals must move together. */
internal fun P3Request.matchesChainScope(rows: List<P3Object>): Boolean =
    action == P3Action.PREVIEW && revision > 0 && (kind in inPlaceChainActions || kind == P3Kind.UPDATE_APPROVED_CHAIN) &&
        (kind != P3Kind.TEST_CHAIN || candidate == "test") && target != candidate &&
        rows.size in 2..32 && rows.distinctBy { it.id }.size == rows.size && rows.any { it.id == target } &&
        rows.all { it.guarded && it.hops == 2 && it.revision == revision && it.old == target && it.next == candidate }

/** Keep only the reviewed display data after signing. The trial still reads the original catalog. */
internal data class ProductChainReview(
    val kind: P3Kind, val target: String, val alias: String, val revision: Long,
    val hops: List<String>, val choice: ChainChoice?, val terminals: List<String>,
) {
    fun matches(read: P2ReadSnapshot): Boolean {
        if (kind !in inPlaceChainActions || read.revision != revision || read.action != P2Capability.PROXIES) return false
        val row = read.rows.singleOrNull { it.id == target } ?: return false
        if (row.alias != alias || row.details.hops != hops || hops.size != 2) return false
        val candidate = when (kind) {
            P3Kind.TEST_CHAIN -> if (choice == null) "test" else return false
            P3Kind.EDIT_CHAIN -> choice?.takeIf { it in row.details.chainChoices }?.id ?: return false
            else -> return false
        }
        return productObjectPreview(read, row, kind, candidate) != null
    }
}

internal fun productChainReview(
    source: P2ReadSnapshot?, target: String?, plan: P3Plan?,
): ProductChainReview? {
    if (source == null || target == null || plan == null || plan.kind !in inPlaceChainActions) return null
    val row = source.rows.singleOrNull { it.id == target } ?: return null
    val candidate = plan.rows.singleOrNull { it.id == target }?.next ?: return null
    val request = productObjectPreview(source, row, plan.kind, candidate) ?: return null
    if (!request.matchesChainScope(plan.rows)) return null
    val choice = if (plan.kind == P3Kind.EDIT_CHAIN)
        row.details.chainChoices.singleOrNull { it.id == candidate } ?: return null else null
    return ProductChainReview(plan.kind, row.id, row.alias, source.revision, row.details.hops.toList(),
        choice, plan.rows.map { it.id }.filterNot { it == target })
}
