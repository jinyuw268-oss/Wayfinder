package org.wayfinder.remote.p0

import java.time.Instant
import java.util.UUID

/** Presentation checks constrain available intents. The session validates every request again. */
internal class MaintenanceReview(
    val state: P3ConnectedState,
    val kind: P3Kind?,
    val canDecide: Boolean,
    val block: ProductActionBlock?,
    val isFeed: Boolean,
    val feed: StagedFeedRefresh?,
    val source: String?,
    val replacing: Boolean,
    val staged: StagedCredential?,
    val keepPaused: Boolean,
    val paused: ProductPausedCheck?,
    val inPlaceChain: Boolean,
    val chain: ProductChainReview?,
    val namesVerified: Boolean,
) {
    val plan = state.plan?.takeIf { state.ref == null && !state.awaiting }
    val reference = state.ref
    val result = state.outcome?.takeIf { reference != null && it.id == reference.id && !state.awaiting }
    val pending = result?.phase == "awaitingConfirmation"
    val trialDeadline = result?.confirmationDeadline()
    val canQuery = reference != null
    val settled = result?.phase in settledProductPhases
    val checked = state.trial?.takeIf { pending && result != null && it.revision > 0 && it.at >= result.serverAt }
    private val consistent = kind != null && kind != P3Kind.PROTECTED_EXIT &&
        isFeed == (kind == P3Kind.REFRESH_FEED) && replacing == (kind == P3Kind.REPLACE_CREDENTIAL) &&
        inPlaceChain == (kind in inPlaceChainActions) && (!keepPaused || kind == P3Kind.STRICT_CHECK)
    val pauseConfirmed = !keepPaused || paused != null && checked?.pausedCheck == paused
    val chainConfirmed = !inPlaceChain || chain != null && checked?.chain == chain
    val canRollback = canDecide && pending && trialDeadline != null

    fun feedValid(now: Instant) = !isFeed || feed != null && !source.isNullOrBlank() && feed.canReviewAt(now)
    fun feedConfirmed(now: Instant) = feedValid(now) && (!isFeed || source == checked?.alias)
    fun credentialValid(now: Instant) = !replacing || plan != null && staged != null &&
        stageCurrent(staged.expiresAt, now) && staged.matchesPlan(plan.rows)
    fun guardCurrent(now: Instant): Boolean {
        val read = checked ?: return false
        if (kind in strictControlActions || read.guardedAt != null)
            return productObservationFresh(read.guardedAt, read.at, now)
        return true
    }

    fun canApply(now: Instant) = namesVerified && plan != null && consistent && canDecide && block == null &&
        plan.kind == kind && now.isBefore(plan.expires) &&
        feedValid(now) && credentialValid(now) &&
        (!keepPaused || paused != null && plan.kind == P3Kind.STRICT_CHECK && paused.matches(plan.rows)) &&
        (!inPlaceChain || chain != null)

    fun canKeep(now: Instant) = namesVerified && consistent && canDecide && pending && trialDeadline != null &&
        (kind != null && checked != null) && now.isBefore(trialDeadline) && block == null &&
        guardCurrent(now) && feedConfirmed(now) && pauseConfirmed && chainConfirmed

    fun request(action: P3Action, now: Instant): P3Request? = when (action) {
        P3Action.APPLY -> plan?.takeIf { canApply(now) }?.let {
            P3Request(action, ref = it.ref, plan = it, idempotency = UUID.randomUUID().toString())
        }
        P3Action.CONFIRM -> reference?.takeIf { canKeep(now) }?.let { P3Request(action, ref = it) }
        P3Action.ROLLBACK -> reference?.takeIf { canRollback && trialDeadline != null && now.isBefore(trialDeadline) }
            ?.let { P3Request(action, ref = it) }
        P3Action.STATUS -> reference?.let { P3Request(action, ref = it) }
        P3Action.PREVIEW -> null
    }
}
