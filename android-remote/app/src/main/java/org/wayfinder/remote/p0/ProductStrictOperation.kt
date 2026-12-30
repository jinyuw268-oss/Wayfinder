package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import java.time.Instant

private val writeTerminalPhases = setOf("confirmed", "rolledBack", "expired", "conflict", "needsLocal")

/** One unresolved write blocks a new one even when another terminal is selected. */
internal fun canStartAnotherStrictOperation(current: ProductStrictOperation?, savedUnresolved: Boolean, now: Instant): Boolean =
    current?.canCreateReplacement(now) ?: !savedUnresolved

/** What the banner on every authorized page says about an unfinished exit trial. */
internal enum class StrictTrialNotice(@get:StringRes val label: Int) {
    AWAITING(R.string.wf_diagnostic_trial_awaiting),
    IN_PROGRESS(R.string.wf_diagnostic_trial_active),
    UNKNOWN(R.string.wf_diagnostic_trial_unknown),
    NEEDS_LOCAL(R.string.wf_diagnostic_trial_local),
}

internal fun strictTrialNotice(operation: ProductStrictOperation?, binding: Binding?, now: Instant): StrictTrialNotice? {
    if (operation == null || operation.binding != binding) return null
    if (!operation.trialRequested && operation.receipt == null && !operation.outcomeUnknown) return null
    if (operation.canCreateReplacement(now)) return null
    val receipt = operation.receipt
    return when {
        receipt?.phase == "needsLocal" -> StrictTrialNotice.NEEDS_LOCAL
        operation.outcomeUnknown || receipt == null || receipt.phase == "preview" -> StrictTrialNotice.UNKNOWN
        receipt.phase != "awaitingConfirmation" -> StrictTrialNotice.IN_PROGRESS
        receipt.confirmBy?.isAfter(now) == true -> StrictTrialNotice.AWAITING
        else -> StrictTrialNotice.UNKNOWN
    }
}

/** Local presentation of one bound operation; never a router permit. */
internal data class ProductStrictOperation(
    val binding: Binding, val preview: ProductWriteReply.Preview,
    val receipt: ProductWriteReply.Receipt? = null, val trialRequested: Boolean = false, val outcomeUnknown: Boolean = false,
    val review: ProductStrictReview? = null,
    val trialRead: ProductStrictTrialRead? = null,
) {
    fun deadlineFor(step: ProductWriteStep): Instant? = when (step) {
        ProductWriteStep.TRIAL -> preview.expiresAt
        ProductWriteStep.CONFIRM, ProductWriteStep.ABORT -> receipt?.confirmBy
        else -> null
    }

    fun command(step: ProductWriteStep, now: Instant, idempotencyKey: String = ""): ProductWriteCommand? {
        if (step.requiresLocalConfirmation && review?.matches(this) != true) return null
        val allowed = when (step) {
            ProductWriteStep.PREVIEW -> false
            ProductWriteStep.STATUS -> idempotencyKey.isEmpty()
            ProductWriteStep.TRIAL -> !trialRequested && !outcomeUnknown && receipt == null && preview.expiresAt.isAfter(now)
            ProductWriteStep.CONFIRM -> trialRead?.matches(this, now) == true
            ProductWriteStep.ABORT -> pendingTrial(now)
        }
        if (!allowed) return null
        return ProductWriteCommand(step, preview.target, preview.after, preview.revision, preview.operationId,
            preview.digest, idempotencyKey).takeIf { it.valid() }
    }

    fun pendingTrial(now: Instant): Boolean = !outcomeUnknown && trialRequested &&
        receipt?.let { it.operationId == preview.operationId && it.phase == "awaitingConfirmation" &&
            it.confirmBy != null && it.confirmBy.isAfter(it.at) && it.confirmBy.isAfter(now) } == true

    fun begin(step: ProductWriteStep): ProductStrictOperation = if (!step.requiresLocalConfirmation) this
        else copy(trialRequested = trialRequested || step == ProductWriteStep.TRIAL, outcomeUnknown = true, trialRead = null)

    fun accept(result: ProductWriteReply): ProductStrictOperation {
        val fresh = result as? ProductWriteReply.Receipt ?: return this
        if (fresh.operationId != preview.operationId || receipt?.at?.isAfter(fresh.at) == true ||
            receipt?.phase == "awaitingConfirmation" && fresh.phase == "awaitingConfirmation" && fresh != receipt ||
            receipt?.phase == "awaitingConfirmation" && fresh.phase in setOf("preview", "preparing") ||
            receipt?.phase in writeTerminalPhases && fresh.phase !in writeTerminalPhases) return this
        return copy(receipt = fresh, outcomeUnknown = false, trialRead = null)
    }

    fun canCreateReplacement(now: Instant): Boolean =
        !outcomeUnknown && receipt?.phase != "needsLocal" &&
            (receipt?.phase in writeTerminalPhases || (!trialRequested && receipt == null) ||
                receipt?.phase == "preview" && !preview.expiresAt.isAfter(now))

    override fun toString() = "[private strict write reference]"
}
