package org.wayfinder.remote.p0

import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.referentialEqualityPolicy
import java.time.Duration
import java.time.Instant

/** Configuration recreation must not restore the authority to submit a credential or approve a trial. */
internal class StrictSession {
    val strictCatalog = mutableStateOf<ProductStrictCatalogResult?>(null, referentialEqualityPolicy())
    val strictAnchor = mutableStateOf<P2ReadSnapshot?>(null, referentialEqualityPolicy())
    val strictImpact = mutableStateOf<ProductStrictPreviewResult?>(null, referentialEqualityPolicy())
    val strictNotice = mutableStateOf("")
    val strictTarget = mutableStateOf<ProductStrictCatalogRequest?>(null)
    val strictOperation = mutableStateOf<ProductStrictOperation?>(null, referentialEqualityPolicy())
    val strictOrigin = mutableStateOf(StrictOrigin.PLAN)
    val strictWriteOpen = mutableStateOf(false)
    val strictWriteNotice = mutableStateOf("")
    val coldStrictReceipt = mutableStateOf<ProductWriteReply.Receipt?>(null)
    val coldReceiptSettled = mutableStateOf(false)
    val productImpactSheet = mutableStateOf(false)
}

internal class MaintenanceSession {
    val maintenanceState = mutableStateOf(P3ConnectedState(), referentialEqualityPolicy())
    val productPlanSource = mutableStateOf<P2ReadSnapshot?>(null, referentialEqualityPolicy())
    val productPlanTarget = mutableStateOf<String?>(null)
    val productPlanKind = mutableStateOf<P3Kind?>(null)
    val productPlanKeepsPause = mutableStateOf(false)
    val productPlanCatalog = mutableStateOf<P2Capability?>(null)
    val storedOutcome = mutableStateOf<P3Outcome?>(null)
    val storedQueryFailed = mutableStateOf(false)
    val credentialStage = mutableStateOf<StagedCredential?>(null, referentialEqualityPolicy())
    val feedStage = mutableStateOf<StagedFeedRefresh?>(null, referentialEqualityPolicy())
    val p4FormGeneration = mutableLongStateOf(0L)

    val active get() = maintenanceState.value.run { awaiting || plan != null || ref != null }

    fun saved(device: ProductDeviceDisplay) = maintenanceState.value.ref == null &&
        (storedOutcome.value != null || device.maintenanceRecent)

    fun same(packet: P2ReadSnapshot, row: P2Row) = productPlanTarget.value == row.id &&
        (productPlanSource.value === packet || maintenanceState.value.ref != null &&
            productPlanCatalog.value == packet.action)
}

private fun trialDeadline(phase: String, at: Instant, deadline: Instant?) = deadline?.takeIf {
    phase == "awaitingConfirmation" && it.isAfter(at) && Duration.between(at, it) <= Duration.ofSeconds(62)
}

/** A receipt can retain an earlier trial's timestamp after the trial has ended. */
internal fun P3Outcome.confirmationDeadline(): Instant? = trialDeadline(phase, serverAt, confirmBy)

/** The server receipt stays authoritative at and after its deadline. Never infer a rollback from the clock. */
internal fun P3ConnectedState.bannerDeadline(): Instant? {
    val receipt = outcome ?: return null
    if (awaiting || receipt.id != ref?.id) return null
    return receipt.confirmationDeadline()
}

internal fun ProductStrictOperation.bannerDeadline(): Instant? {
    val result = receipt ?: return null
    if (outcomeUnknown || !trialRequested || result.operationId != preview.operationId) return null
    return trialDeadline(result.phase, result.at, result.confirmBy)
}

/** Short-lived, synchronous mapping. No system calls, saved state, command execution or retained callbacks. */
internal class ProductActionProjection(
    private val state: ProductWorkspaceUiState, private val proof: ProductAuthorityLease,
    private val reads: ProductReadSession, private val now: Instant,
) {
    private val productViews = reads.pages.value
    private val maintenance = reads.maintenance
    private val busy = reads.busy.value
    private val watching = reads.watching.value
    private val deviceState = reads.device.value
    private val renewalPending = state.interruption != null
    private val active = maintenance.active
    private val savedMaintenanceVisible = maintenance.saved(deviceState)

    fun strict(binding: Binding?): StrictDisplay {
        val operationState = reads.strict
        val strictCatalog = operationState.strictCatalog.value
        val strictAnchor = operationState.strictAnchor.value
        val strictOperation = operationState.strictOperation.value
        val coldReceiptSettled = operationState.coldReceiptSettled.value
        val strictImpact = operationState.strictImpact.value
        val strictTarget = operationState.strictTarget.value
        val strictNotice = operationState.strictNotice.value
        val productImpactSheet = operationState.productImpactSheet.value
        val strictOrigin = operationState.strictOrigin.value
        val strictWriteNotice = operationState.strictWriteNotice.value
        val strictWriteOpen = operationState.strictWriteOpen.value
        val coldStrictReceipt = operationState.coldStrictReceipt.value
        val writable = proof.grants.strictWrite
        val operation = strictOperation?.takeIf { writable && it.binding == binding }
        val pending = !canStartAnotherStrictOperation(strictOperation, deviceState.strictStored && !coldReceiptSettled, now)
        val packet = state.pages[P2Capability.STRICT]
        val details = if (renewalPending) emptyMap() else strictDetails(packet, proof, productViews,
            strictCatalog?.takeIf { strictAnchor === packet }, strictImpact, strictTarget, strictNotice, operation,
            !watching && !active && !savedMaintenanceVisible, now)
        val sheet = if (strictWriteOpen && operation != null)
            strictSheet(operation, proof, productViews, watching, deviceState.canConfirm && !renewalPending, now)
        else null
        return StrictDisplay(
            writable, busy, watching, !renewalPending && (strictOperation == null || operation != null),
            pending, details, productImpactSheet, strictOrigin, sheet, operation?.preview?.operationId,
            operation?.receipt?.takeIf { !operation.outcomeUnknown && it.operationId == operation.preview.operationId },
            operation == null || (operation.outcomeUnknown && !busy),
            strictTrialNotice(operation, binding, now), operation?.bannerDeadline()?.takeUnless { renewalPending },
            strictWriteNotice,
            recheck = operation != null && operation.trialRequested && !operation.canCreateReplacement(now) &&
                P2Capability.STRICT in state.available,
            lookupOnly = operation?.review == null, stored = deviceState.strictStored,
            recent = strictOperation == null && !coldReceiptSettled && deviceState.strictRecent,
            accessible = deviceState.strictAvailable, cold = coldStrictReceipt.takeIf { writable },
        )
    }

    fun maintenance(
        review: StagedFeedRefresh?, chain: ProductChainReview?, credential: StagedCredential?,
        pausedCheck: ProductPausedCheck?, name: (String) -> String?,
    ): MaintenanceDisplay {
        val previous = !canStartAnotherStrictOperation(reads.strict.strictOperation.value,
            deviceState.strictStored && !reads.strict.coldReceiptSettled.value, now)
        val current = maintenance.maintenanceState.value
        val kind = maintenance.productPlanKind.value
        val feedStage = maintenance.feedStage.value
        val credentialStage = maintenance.credentialStage.value
        val productPlanTarget = maintenance.productPlanTarget.value
        val source = review?.let { name(it.target) }
        val names = maintenanceNamesVerified(current, kind, productPlanTarget, review, chain, name)
        val block = kind?.let { proof.maintenanceBlock(productViews, it, productPlanTarget, now, current.trial) }
        val waiting = busy || watching || renewalPending
        val draft = credentialStage ?: feedStage?.takeIf { it.replacesCredential }
        val objects = buildMap {
            for ((type, packet) in state.pages) {
                if (type !in maintenanceCatalogs || packet !== productViews[type]) continue
                val labels = productReviewNames(state.pages, state.available, proof.grants, packet.revision, now)
                for (row in packet.rows) {
                    val same = maintenance.same(packet, row)
                    val reason = visibleProductActions(proof.grants, packet, row)
                        .firstNotNullOfOrNull { proof.changeBlock(productViews, it, row.id, now) }
                    put(type to row.id, ObjectDisplay(packet, row, proof.grants, maintenance.p4FormGeneration.longValue, same,
                        feedStage.takeIf { same }, credentialStage.takeIf { same }, draft.takeIf { same },
                        same && draft != null && !busy && !current.awaiting && current.ref == null, reason, labels))
                }
            }
        }
        return MaintenanceDisplay(current, kind, current.bannerDeadline().takeUnless { renewalPending }, active, waiting,
            waiting || previous || savedMaintenanceVisible, previous, !renewalPending,
            kind != null && productAllowsMutation(proof.grants, kind), review, source,
            credential, maintenance.productPlanKeepsPause.value, pausedCheck, chain, name, names, block, reads.status.value,
            savedMaintenanceVisible, maintenance.storedOutcome.value, maintenance.storedQueryFailed.value,
            deviceState.maintenanceAvailable, objects)
    }
}
