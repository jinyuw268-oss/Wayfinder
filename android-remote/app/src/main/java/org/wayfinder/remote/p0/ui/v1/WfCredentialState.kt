package org.wayfinder.remote.p0.ui.v1

import java.time.Instant
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.StagedCredential
import org.wayfinder.remote.p0.fullDeviceId
import org.wayfinder.remote.p0.privateObjectId
import org.wayfinder.remote.p0.stageCurrent
import org.wayfinder.remote.p0.validFeedSecret

internal enum class WfCredentialStep { KEEP, EDIT, REVIEW }
internal enum class WfCredentialReset { REVISION, INACTIVE }

/** Presentation only. Never capture a credential, a text field, or a receipt in undoable state. */
internal class WfCredentialDraft(
    val version: Long?,
    val step: WfCredentialStep = WfCredentialStep.KEEP,
    val reset: WfCredentialReset? = null,
) {
    fun reconcile(current: Long?, available: Boolean, dirty: Boolean): WfCredentialDraft {
        if (version == current && available && (step != WfCredentialStep.REVIEW || dirty)) return this
        if (version == current && !dirty && step == initial()) return this
        val reason = when {
            dirty && version != current -> WfCredentialReset.REVISION
            dirty -> WfCredentialReset.INACTIVE
            else -> reset
        }
        return WfCredentialDraft(current, reset = reason)
    }

    private fun initial() = WfCredentialStep.KEEP
    fun edit() = WfCredentialDraft(version, WfCredentialStep.EDIT)
    fun review() = if (step == WfCredentialStep.EDIT)
        WfCredentialDraft(version, WfCredentialStep.REVIEW) else this

    fun ready(current: Long?, active: Boolean, target: String, filled: Boolean, valid: Boolean) =
        active && current == version && (version ?: 0L) > 0L &&
            step != WfCredentialStep.KEEP && privateObjectId.matches(target) && filled && valid
}

internal fun wfCredentialTokenValid(input: CharSequence, subscription: Boolean): Boolean {
    if (!subscription || input.isEmpty()) return true
    val bytes = input.toString().toByteArray(Charsets.UTF_8)
    return try { validFeedSecret(bytes) } finally { bytes.fill(0) }
}

internal fun wfCredentialName(id: String, alias: String?): String? =
    alias?.takeUnless { it.isBlank() || it.trim() == id }

internal enum class WfCredentialBlock { SCOPE, UNKNOWN, EXPIRED, UNNAMED }

internal class WfCredentialProjection(
    val block: WfCredentialBlock?, val labels: List<Pair<String, String>> = emptyList(),
) {
    fun matches(current: WfCredentialProjection) =
        block == null && current.block == null && labels == current.labels
}

/** The host still validates authority and the complete preview at dispatch. */
internal fun wfCredentialProjection(
    receipt: StagedCredential, source: P2Row?, version: Long?,
    now: Instant, name: (String) -> String?,
): WfCredentialProjection {
    if (source == null || source.id != receipt.target || version != receipt.revision ||
        source.id !in receipt.targets || receipt.revision <= 0L || !fullDeviceId.matches(receipt.reference))
        return WfCredentialProjection(WfCredentialBlock.SCOPE)
    if (receipt.expiresAt == null) return WfCredentialProjection(WfCredentialBlock.UNKNOWN)
    if (!stageCurrent(receipt.expiresAt, now)) return WfCredentialProjection(WfCredentialBlock.EXPIRED)
    val labels = receipt.targets.map { id ->
        val label = wfCredentialName(id, if (id == source.id) source.alias else name(id))
            ?: return WfCredentialProjection(WfCredentialBlock.UNNAMED)
        id to label
    }
    return WfCredentialProjection(null, labels)
}
