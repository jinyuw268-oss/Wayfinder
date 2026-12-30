package org.wayfinder.remote.p0

import org.wayfinder.remote.p0.ui.v1.wfRowOrdinal

/** Whether a renewed proof grants exactly what the current one does. The diagnostic session changes each time. */
internal fun ProductAuthorityLease.sameAuthority(other: ProductAuthorityLease): Boolean =
    grants == other.grants && capabilities == other.capabilities &&
        diagnostic?.copy(presentationSession = "") == other.diagnostic?.copy(presentationSession = "")

/** Whether a draft made on [anchor] still describes the same object on [fresh]. */
internal fun sameDraftObject(anchor: P2ReadSnapshot, fresh: P2ReadSnapshot?, target: String): Boolean {
    if (fresh == null || fresh.action != anchor.action || fresh.revision != anchor.revision ||
        fresh.productGrants != anchor.productGrants) return false
    val before = anchor.rows.singleOrNull { it.id == target } ?: return false
    val after = fresh.rows.singleOrNull { it.id == target } ?: return false
    // Subscription and route states only age with time; a terminal state is part of what was reviewed.
    if (anchor.action == P2Capability.STRICT && (before.state != after.state ||
        !anchor.protectedTerminal(before, anchor.at) || !fresh.protectedTerminal(after, fresh.at) ||
        before.details.failedHop != after.details.failedHop)) return false
    return before.alias == after.alias && before.details.kind == after.details.kind &&
        before.details.hops == after.details.hops && before.details.members == after.details.members &&
        before.details.chainChoices == after.details.chainChoices &&
        before.details.actions == after.details.actions
}

/** An exit choice stays only while the terminal it was read for looks the same on the re-read page. */
internal fun strictChoiceHolds(anchor: P2ReadSnapshot?, fresh: P2ReadSnapshot?, choice: ProductStrictCatalogResult): Boolean =
    anchor != null && fresh != null && anchor.revision == choice.revision &&
        sameDraftObject(anchor, fresh, choice.target) &&
        anchor.wfRowOrdinal(choice.target) == fresh.wfRowOrdinal(choice.target)

/** A paused check stays confirmable only while the terminal is still blocked on the same path. */
internal fun pausedEvidenceHolds(check: ProductPausedCheck, fresh: P2ReadSnapshot?): Boolean =
    fresh != null && pausedCheckScope(fresh, check.target) == check

/** Replaces the re-read pages. A page read after the renewal started stays, as does history already paged in. */
internal fun renewedViews(
    current: Map<P2Capability, P2ReadSnapshot>, fresh: Map<P2Capability, P2ReadSnapshot>,
): Map<P2Capability, P2ReadSnapshot> = current + fresh.mapValues { (action, next) ->
    val shown = current[action]
    if (shown != null && shown.at.isAfter(next.at)) shown else keepOlderEvents(shown, next)
}

/** Keeps older records behind a re-read first page when the two overlap and nothing about them changed. */
internal fun keepOlderEvents(shown: P2ReadSnapshot?, next: P2ReadSnapshot): P2ReadSnapshot {
    val loaded = shown?.details?.events ?: return next
    val page = next.details.events ?: return next
    if (shown.revision != next.revision || shown.details.role != next.details.role ||
        shown.productGrants != next.productGrants) return next
    val oldest = page.minOfOrNull { it.revision } ?: return next
    val older = loaded.filter { it.revision < oldest }
    if (older.isEmpty() || loaded.none { it.revision >= oldest }) return next
    return next.copy(details = next.details.copy(
        events = (page + older).sortedByDescending { it.at }.take(256), nextBefore = shown.details.nextBefore))
}
