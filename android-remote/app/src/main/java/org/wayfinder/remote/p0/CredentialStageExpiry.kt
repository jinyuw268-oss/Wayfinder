package org.wayfinder.remote.p0

import java.time.Instant
import java.time.OffsetDateTime
import org.json.JSONObject

internal const val STAGE_EXPIRY_CAP = "stage.expiry"

/** Keep presentation and Android resources out of channel and parser code.
 * The shared exception carries only a local, fixed reason through exchange(). */
internal enum class CredentialStageIssue {
    UNSUPPORTED, UNVERIFIED, EXPIRED, DENIED, CANCELLED, INVALID_TOKEN, CHANGED;

    fun failure(): LoginFailure = LoginFailure(FailureLabel.UNVERIFIED, credentialIssue = this)

    companion object {
        fun from(failure: LoginFailure): CredentialStageIssue? = failure.credentialIssue
    }
}

/** Checked on the actual staging channel, before encoding any replacement. */
internal fun requestStageExpiry(replacing: Boolean, offered: Boolean): Boolean {
    if (!replacing) return false
    if (!offered) throw CredentialStageIssue.UNSUPPORTED.failure()
    return true
}

private val stageTime = Regex("""[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?Z""")

// The existing source clock tolerance is 15 s. A timestamp outside the
// server's two-minute window never authorizes extra time on the phone.
internal fun stageCurrent(until: Instant?, now: Instant): Boolean =
    until != null && now < until && until <= now.plusSeconds(135)

internal fun readStageExpiry(
    item: JSONObject, requested: Boolean, now: Instant, observedAt: Instant? = null,
): Instant? {
    if (!requested) {
        require(!item.has("expiresAt"))
        return null
    }
    val value = item.opt("expiresAt") as? String
    val until = value?.takeIf(stageTime::matches)?.let { runCatching { OffsetDateTime.parse(it).toInstant() }.getOrNull() }
    if (until == null || observedAt != null && until != observedAt.plusSeconds(120)) {
        throw CredentialStageIssue.UNVERIFIED.failure()
    }
    if (!stageCurrent(until, now)) throw CredentialStageIssue.EXPIRED.failure()
    return until
}

internal fun StagedCredential.currentFor(source: P2ReadSnapshot, now: Instant): Boolean =
    stageCurrent(expiresAt, now) && source.action == P2Capability.PROXIES && source.revision == revision &&
        source.rows.singleOrNull { it.id == target }?.let {
            it.details.kind in setOf("residential", "chain") && it.allowsProductAction(P3Kind.REPLACE_CREDENTIAL)
        } == true

internal fun StagedCredential.matchesPlan(rows: List<P3Object>): Boolean = try {
    requireCredentialPreviewScope(credentialPreviewRequest(this), rows)
    true
} catch (_: IllegalArgumentException) {
    false
}

internal fun stageReferenceLabel(reference: String): String {
    require(fullDeviceId.matches(reference))
    return reference.take(8) + "…" + reference.takeLast(8)
}
