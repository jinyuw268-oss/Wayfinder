package org.wayfinder.remote.p0

import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfV1Access
import org.wayfinder.remote.p0.ui.v1.flow.WfPairState
import org.wayfinder.remote.p0.ui.v1.flow.WfReadOnlyImpact
import org.wayfinder.remote.p0.ui.v1.wfStrictOrdinals

internal enum class ProductPairImport { BLOCK_EXISTING, KEEP_SESSION, LOAD_NEW }

/** Do not delete encrypted existing bindings as a side effect of importing a QR. */
internal fun productPairImport(hasSaved: Boolean, current: Binding?, candidate: Binding): ProductPairImport =
    when {
        current == candidate -> ProductPairImport.KEEP_SESSION
        hasSaved || current != null -> ProductPairImport.BLOCK_EXISTING
        else -> ProductPairImport.LOAD_NEW
    }

internal data class ProductLoginDraft(val binding: Binding, val clientId: String) {
    fun matches(current: Binding?, enteredClientId: String): Boolean =
        current == binding && enteredClientId == clientId
    override fun toString(): String = "[private login draft]"
}

/** Same-process browser round-trip only. Never reconstructed from the callback Intent. */
internal fun productPendingLoginDraft(pending: Pending?, now: Instant): ProductLoginDraft? =
    pending?.takeIf { it.expiresAt.isAfter(now) }?.let { ProductLoginDraft(it.binding, it.requestedClientId) }

/** The screen outside the authorized workspace. A reason the router stated comes before the entry state. */
internal fun productAccess(locked: Boolean, refusal: FailureKind?, entry: ProductEntry, signInRequired: Boolean,
    setupRequested: Boolean): WfV1Access = when {
    locked -> WfV1Access.LOCKED
    refusal == FailureKind.REVOKED -> WfV1Access.REVOKED
    entry == ProductEntry.AUTHORIZED -> WfV1Access.AUTHORIZED
    refusal == FailureKind.FROZEN -> WfV1Access.FROZEN
    refusal == FailureKind.APPROVAL_REQUIRED -> WfV1Access.PENDING_APPROVAL
    // The login service refused the saved or current sign-in.
    refusal == FailureKind.ACCESS_REJECTED || entry == ProductEntry.NEEDS_SIGN_IN && signInRequired ->
        WfV1Access.SESSION_EXPIRED
    else -> when (entry) {
        ProductEntry.WELCOME -> WfV1Access.UNBOUND
        ProductEntry.PENDING_APPROVAL -> WfV1Access.PENDING_APPROVAL
        ProductEntry.NEEDS_SIGN_IN -> WfV1Access.NEEDS_SIGN_IN
        ProductEntry.VERIFY_DEVICE -> if (setupRequested) WfV1Access.UNBOUND else WfV1Access.NEEDS_DEVICE_CHECK
        ProductEntry.AUTHORIZED -> WfV1Access.AUTHORIZED
    }
}

internal enum class ProductBindingSurface { WELCOME, GUIDE, FORM, CURRENT }

internal fun productMissingBrowserLoginSurface(hasSession: Boolean, hasBinding: Boolean):
    ProductBindingSurface? = when {
    hasSession -> null
    hasBinding -> ProductBindingSurface.FORM
    else -> ProductBindingSurface.GUIDE
}

internal fun productBindingSurface(
    locked: Boolean,
    entry: ProductEntry,
    showWelcome: Boolean,
    guideRequested: Boolean,
    showForm: Boolean,
): ProductBindingSurface = when {
    locked || entry == ProductEntry.AUTHORIZED -> ProductBindingSurface.CURRENT
    guideRequested && entry in setOf(ProductEntry.WELCOME, ProductEntry.NEEDS_SIGN_IN) ->
        ProductBindingSurface.GUIDE
    showForm -> ProductBindingSurface.FORM
    showWelcome && entry == ProductEntry.WELCOME -> ProductBindingSurface.WELCOME
    else -> ProductBindingSurface.CURRENT
}

// TakePicture delegates permission to another app. This process has
// no CAMERA permission and cannot infer a denial from a canceled result.
internal fun productPairSheetState(qr: QrPairing?, receipt: PairReceipt?, canceled: Boolean): WfPairState = when {
    qr != null -> WfPairState.ReviewIdentity.from(qr)
    receipt != null -> WfPairState.Waiting.from(receipt)
    canceled -> WfPairState.Fault.CAMERA_CANCELED
    else -> WfPairState.Scan
}

internal fun productStrictV1Impact(
    packet: P2ReadSnapshot, requested: ProductStrictCatalogRequest,
    catalog: ProductStrictCatalogResult, preview: ProductStrictPreviewResult,
): WfReadOnlyImpact? {
    if (packet.action != P2Capability.STRICT || packet.revision != requested.revision ||
        !catalog.validFor(requested) || !preview.matches(catalog)) return null
    val row = packet.rows.singleOrNull { it.id == requested.target } ?: return null
    val candidate = catalog.choices.singleOrNull { it.id == preview.after } ?: return null
    return WfReadOnlyImpact(row.alias, catalog.activeLabel, candidate.label, preview.revision, preview.requiredHops,
        wfStrictOrdinals(packet, catalog, preview.after))
}
