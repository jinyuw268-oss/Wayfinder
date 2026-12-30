package org.wayfinder.remote.p0

import java.time.Instant

internal const val PRODUCT_OBSERVATION_SECONDS = 120L
internal data class ProductGuards(val global: Boolean, val resident: Boolean) {
    val intact get() = global && resident
}
internal data class ProductPanelCheck(val responding: Boolean, val at: Instant)

/** A new envelope must never extend a sample's lifetime. Both boundaries include the last instant. */
internal fun productObservationFresh(sample: Instant?, snapshotAt: Instant, now: Instant): Boolean =
    sample != null && sample <= snapshotAt && snapshotAt <= now &&
        sample >= snapshotAt.minusSeconds(PRODUCT_OBSERVATION_SECONDS) &&
        sample >= now.minusSeconds(PRODUCT_OBSERVATION_SECONDS)

internal fun P2Row.currentGuards(snapshotAt: Instant, now: Instant): ProductGuards? =
    details.guards?.takeIf {
        state in setOf("ready", "blocked", "paused", "guardOnly") && guardHealthy == it.intact &&
            productObservationFresh(lastChecked, snapshotAt, now)
    }

internal fun P2ReadSnapshot.protectedTerminal(row: P2Row, now: Instant): Boolean =
    action == P2Capability.STRICT && productGrants.offersEvidence(action, "catalog") &&
        rows.singleOrNull { it.id == row.id } === row && row.currentGuards(at, now)?.intact == true

internal fun P2ReadSnapshot.currentPanel(now: Instant): ProductPanelCheck? {
    if (action != P2Capability.HEALTH || !productGrants.offersEvidence(action, "catalog")) return null
    val panel = rows.firstOrNull()?.details?.panel ?: return null
    return panel.takeIf { productObservationFresh(it.at, at, now) && rows.all { row -> row.details.panel == it } }
}

internal enum class ProductKernel { AVAILABLE, UNAVAILABLE, UNKNOWN }

internal fun P2Row.currentKernel(snapshotAt: Instant, now: Instant): ProductKernel {
    if (!productObservationFresh(lastChecked, snapshotAt, now)) return ProductKernel.UNKNOWN
    return when (state) {
        "available", "ok" -> ProductKernel.AVAILABLE
        "unavailable", "error" -> ProductKernel.UNAVAILABLE
        else -> ProductKernel.UNKNOWN
    }
}

internal fun P2ReadSnapshot.currentKernel(now: Instant): ProductKernel {
    if (action != P2Capability.HEALTH && action != P2Capability.OVERVIEW) return ProductKernel.UNKNOWN
    return rows.map { it.currentKernel(at, now) }.distinct().singleOrNull() ?: ProductKernel.UNKNOWN
}

internal enum class ProductActionBlock(val message: Int) {
    PANEL(R.string.wf_health_wait_panel),
    KERNEL(R.string.wf_health_wait_kernel),
    PROTECTION(R.string.wf_health_wait_guards),
}

/** Applies only to business changes. A missing optional read grant is not a service failure. */
internal fun ProductAuthorityLease.businessBlock(
    pages: Map<P2Capability, P2ReadSnapshot>, kind: P3Kind, now: Instant,
): ProductActionBlock? {
    fun page(action: P2Capability) = pages[action]?.takeIf {
        capabilities.has(action) && it.action == action && it.productGrants == grants
    }
    val health = page(P2Capability.HEALTH)
    if (capabilities.has(P2Capability.HEALTH) && grants.offersEvidence(P2Capability.HEALTH, "catalog") &&
        health?.currentPanel(now)?.responding != true) return ProductActionBlock.PANEL

    // The ordinary member selector uses the active routing generation. Strict probes use their own manager.
    if (kind == P3Kind.SELECT_APPROVED_MEMBER) {
        val sources = listOfNotNull(health, page(P2Capability.OVERVIEW))
        if (sources.any { it.currentKernel(now) == ProductKernel.UNAVAILABLE } ||
            capabilities.has(P2Capability.HEALTH) && grants.snapshotEvidence &&
                health?.currentKernel(now) != ProductKernel.AVAILABLE) return ProductActionBlock.KERNEL
    }
    return null
}

internal fun ProductAuthorityLease.changeBlock(
    pages: Map<P2Capability, P2ReadSnapshot>, kind: P3Kind, target: String?, now: Instant,
): ProductActionBlock? {
    businessBlock(pages, kind, now)?.let { return it }
    if (kind !in strictControlActions && kind != P3Kind.PROTECTED_EXIT) return null
    val packet = pages[P2Capability.STRICT]
    val row = packet?.rows?.singleOrNull { it.id == target }
    return if (packet != null && packet.productGrants == grants && capabilities.has(P2Capability.STRICT) &&
        row != null && packet.protectedTerminal(row, now)) null else ProductActionBlock.PROTECTION
}

/** Only a fresh, separately checked receipt may supersede the older pre-trial list. */
internal fun ProductAuthorityLease.strictWriteBlock(
    pages: Map<P2Capability, P2ReadSnapshot>, target: String, now: Instant, trial: ProductStrictOperation?,
): ProductActionBlock? {
    businessBlock(pages, P3Kind.PROTECTED_EXIT, now)?.let { return it }
    val packet = pages[P2Capability.STRICT]
    val checked = trial?.trialRead
    if (checked != null && trial.preview.target == target && checked.matches(trial, now) &&
        capabilities.has(P2Capability.STRICT) && packet?.productGrants == grants && checked.holdsOn(packet)) return null
    if (trial != null && trial.trialRequested) return ProductActionBlock.PROTECTION
    return changeBlock(pages, P3Kind.PROTECTED_EXIT, target, now)
}

internal fun ProductAuthorityLease.maintenanceBlock(
    pages: Map<P2Capability, P2ReadSnapshot>, kind: P3Kind, target: String?, now: Instant, trial: ProductTrialRead?,
): ProductActionBlock? {
    if (trial != null && !trial.protectionCurrent(kind, now)) return ProductActionBlock.PROTECTION
    return changeBlock(pages, kind, target, now)
}

internal fun P3Action.requiresBusinessHealth() = this != P3Action.STATUS && this != P3Action.ROLLBACK

internal fun ProductWriteStep.requiresBusinessHealth() = this != ProductWriteStep.STATUS && this != ProductWriteStep.ABORT
