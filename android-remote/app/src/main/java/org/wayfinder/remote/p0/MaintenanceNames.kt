package org.wayfinder.remote.p0

/**
 * The reference may outlive a page. Keep status and rollback available, but require
 * local display names for every object before accepting a new change or a trial.
 */
internal fun maintenanceNamesVerified(
    state: P3ConnectedState, kind: P3Kind?, target: String?,
    feed: StagedFeedRefresh?, chain: ProductChainReview?, name: (String) -> String?,
): Boolean {
    if (kind == null || target.isNullOrBlank() || state.awaiting) return false
    fun known(id: String) = maintenanceName(id, feed, name) != null
    if (kind in inPlaceChainActions && (chain == null || chain.kind != kind || chain.target != target ||
            !chain.alias.usableName(target) || chain.terminals.isEmpty() || !chain.terminals.all(::known))) return false
    if (state.ref != null) {
        val outcome = state.outcome ?: return false
        val trial = state.trial ?: return false
        return state.plan == null && outcome.id == state.ref.id && outcome.phase == "awaitingConfirmation" &&
            trial.alias.usableName(target) && (kind !in inPlaceChainActions || trial.chain == chain)
    }
    val plan = state.plan ?: return false
    if (plan.kind != kind || plan.rows.none { it.id == target }) return false
    if (kind in inPlaceChainActions)
        return chain != null && plan.rows.map { it.id }.toSet() == chain.terminals.toSet() + target
    if (kind == P3Kind.REFRESH_FEED && (feed == null || feed.target != target || !feed.consistentApplication()))
        return false
    return plan.rows.all { row ->
        known(row.id) && when (kind) {
            P3Kind.SELECT_APPROVED_MEMBER, P3Kind.UPDATE_APPROVED_CHAIN -> known(row.old) && known(row.next)
            else -> true
        }
    }
}

private fun String?.usableName(id: String): Boolean = !isNullOrBlank() && this != id

/** The guarded feed receipt may name an authorized consumer outside the source catalog. */
internal fun maintenanceName(id: String, feed: StagedFeedRefresh?, name: (String) -> String?): String? {
    val value = feed?.impact?.singleOrNull { it.id == id }?.alias ?: name(id)
    return value?.takeIf { it.usableName(id) }
}

/** Only object references require labels. Credential digests and protocol states never do. */
internal fun maintenancePlanLabels(
    rows: List<P3Object>, kind: P3Kind, name: (String) -> String?,
): List<Pair<String, String>> {
    val ids = linkedSetOf<String>()
    for (row in rows) {
        ids.add(row.id)
        if (kind == P3Kind.SELECT_APPROVED_MEMBER || kind == P3Kind.UPDATE_APPROVED_CHAIN ||
            kind == P3Kind.PROTECTED_EXIT) {
            ids.add(row.old)
            ids.add(row.next)
        }
    }
    return ids.mapNotNull { id -> name(id)?.let { id to it } }
}
