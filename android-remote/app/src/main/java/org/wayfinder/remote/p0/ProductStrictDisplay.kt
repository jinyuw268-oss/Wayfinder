package org.wayfinder.remote.p0

import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfStrictOrdinals
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteIntent
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteLabels
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteSheetState
import org.wayfinder.remote.p0.ui.v1.flow.ProductTrialProtection
import org.wayfinder.remote.p0.ui.v1.flow.WfReadOnlyImpact
import org.wayfinder.remote.p0.ui.v1.wfTrialListed

internal enum class StrictOrigin { PLAN, DETAIL, BANNER, SETTINGS, RECHECK }

internal class StrictDetailDisplay(
    val packet: P2ReadSnapshot, val row: P2Row, val request: ProductStrictCatalogRequest,
    val options: ProductStrictCatalogResult?, val result: ProductStrictPreviewResult?,
    val impact: WfReadOnlyImpact?, val plan: Boolean, val receipt: Boolean,
    val block: ProductActionBlock?, val note: String, val writable: Boolean,
)

internal class StrictDisplay(
    val writable: Boolean, val busy: Boolean, val watching: Boolean, val canFocus: Boolean,
    val pending: Boolean, val details: Map<String, StrictDetailDisplay>, val impactOpen: Boolean,
    val origin: StrictOrigin, val sheet: ProductStrictWriteSheetState?,
    val operation: String?, val feedback: ProductWriteReply.Receipt?, val feedbackBlocked: Boolean,
    val notice: StrictTrialNotice?, val deadline: Instant?, val message: String, val recheck: Boolean, val lookupOnly: Boolean,
    val stored: Boolean, val recent: Boolean, val accessible: Boolean, val cold: ProductWriteReply.Receipt?,
)

internal sealed interface StrictInspectionIntent {
    data object Options : StrictInspectionIntent
    class Preview(val choice: ProductStrictChoice) : StrictInspectionIntent
    class Impact(val visible: Boolean) : StrictInspectionIntent
    data object Plan : StrictInspectionIntent
}

internal class StrictEvents(
    val inspect: (StrictDetailDisplay, StrictInspectionIntent) -> Unit,
    val open: (StrictOrigin) -> Unit, val close: () -> Unit,
    val submit: (ProductStrictWriteIntent, () -> Unit) -> Unit,
    val recheck: () -> Unit, val queryStored: () -> Unit,
)

/** Resolve a selection against one terminal snapshot and its exact approved catalog. */
internal fun strictDetails(
    packet: P2ReadSnapshot?, proof: ProductAuthorityLease, pages: Map<P2Capability, P2ReadSnapshot>,
    catalog: ProductStrictCatalogResult?, impact: ProductStrictPreviewResult?, target: ProductStrictCatalogRequest?,
    message: String, operation: ProductStrictOperation?, allowWrite: Boolean, now: Instant,
): Map<String, StrictDetailDisplay> {
    if (packet == null || packet.action != P2Capability.STRICT || !proof.capabilities.has(packet.action) ||
        proof.grants != packet.productGrants || !proof.grants.strictCatalog || !proof.grants.strictPreview)
        return emptyMap()
    val unique = packet.rows.groupBy { it.id }
    return buildMap {
        for ((id, matches) in unique) {
            val row = matches.singleOrNull() ?: continue
            if (row.state == "paused" || row.details.kind == "pair") continue
            val request = ProductStrictCatalogRequest(id, packet.revision)
            val options = catalog?.takeIf { it.validFor(request) }
            val result = impact?.takeIf { options != null && it.matches(options) }
            val readOnly = if (options != null && result != null)
                productStrictV1Impact(packet, request, options, result) else null
            val writable = allowWrite && proof.grants.strictWrite
            val plan = writable && options != null && result != null && result.after in options.writableChoices &&
                !options.activeLabel.isNullOrBlank() &&
                options.choices.singleOrNull { it.id == result.after }?.let { wfTrialListed(options, it) } == true
            val block = if (writable) proof.changeBlock(pages, P3Kind.PROTECTED_EXIT, id, now) else null
            put(id, StrictDetailDisplay(packet, row, request, options, result, readOnly, plan,
                writable && operation?.preview?.target == id, block, if (request == target) message else "", writable))
        }
    }
}

internal fun strictSheet(
    operation: ProductStrictOperation, proof: ProductAuthorityLease,
    pages: Map<P2Capability, P2ReadSnapshot>, watching: Boolean, canWrite: Boolean, now: Instant,
): ProductStrictWriteSheetState {
    val review = operation.review?.takeIf { it.matches(operation) }
    val labels = review?.labels ?: ProductStrictWriteLabels("", null, null)
    val checked = operation.trialRead?.takeIf { it.matches(operation, now) }
    val block = proof.strictWriteBlock(pages, operation.preview.target, now, operation)
    return ProductStrictWriteSheetState(operation.preview, labels, operation.receipt,
        canWrite = canWrite && !watching, canQuery = !watching,
        trialRequested = operation.trialRequested, outcomeUnknown = operation.outcomeUnknown,
        protectedAt = checked?.checked, blockReason = block,
        ordinals = review?.ordinals ?: WfStrictOrdinals(),
        protection = checked?.let { if (it.blocked) ProductTrialProtection.BLOCKED else ProductTrialProtection.READY })
}

/** Resolve the action from the exact displayed preview. Time, authority and idempotency are checked again on send. */
internal fun strictStep(
    intent: ProductStrictWriteIntent, operation: ProductStrictOperation, now: Instant,
): ProductWriteStep? {
    val labels = operation.review?.takeIf { it.matches(operation) }?.labels
    return when (intent) {
        is ProductStrictWriteIntent.RequestTrial -> ProductWriteStep.TRIAL.takeIf {
            intent.preview === operation.preview && labels?.complete == true }
        is ProductStrictWriteIntent.QueryReceipt -> ProductWriteStep.STATUS.takeIf { intent.preview === operation.preview }
        is ProductStrictWriteIntent.KeepTrial -> ProductWriteStep.CONFIRM.takeIf {
            intent.preview === operation.preview && intent.receipt === operation.receipt &&
                operation.trialRead?.matches(operation, now) == true }
        is ProductStrictWriteIntent.RollbackTrial -> ProductWriteStep.ABORT.takeIf {
            intent.preview === operation.preview && intent.receipt === operation.receipt && labels?.complete == true }
    }
}
