package org.wayfinder.remote.p0

import java.time.Duration
import java.time.Instant
import org.json.JSONObject

internal const val PRODUCT_INVITE = "device.invite"
internal const val PRODUCT_CONFIRM_INVITE = "device.confirmInvite"
internal val inviteConfirmationCode = Regex("[a-f0-9]{8}")

internal fun ProductGrants.allowsInvites(): Boolean = snapshotDetails &&
    actions.containsAll(setOf("device.revoke", PRODUCT_INVITE, PRODUCT_CONFIRM_INVITE))

/** Only a non-self revocation receipt can start this foreground-only flow. */
internal class ProductInvite(
    val actor: String, val lost: ProductPhone, private val session: Any, private val issueUntil: Long,
    val receipt: InviteReceipt? = null,
) {
    val action get() = if (receipt == null) PRODUCT_INVITE else PRODUCT_CONFIRM_INVITE

    fun valid(now: Instant, elapsed: Long) = receipt?.valid(now, elapsed) ?: (elapsed < issueUntil)

    /** The issuance window uses elapsed time only. An issued invitation has its
     * own server and monotonic deadlines. Display only. */
    fun displayUntil(now: Instant, elapsed: Long): Instant =
        receipt?.displayUntil(now, elapsed) ?: now.plusMillis((issueUntil - elapsed).coerceAtLeast(0))

    fun allowed(
        identity: Any, grants: ProductGrants, packet: P2ReadSnapshot, now: Instant, elapsed: Long,
    ) = identity === session && valid(now, elapsed) && grants.allowsInvites() &&
        packet.action == P2Capability.OVERVIEW && packet.productGrants.allowsInvites() &&
        packet.rows.isNotEmpty() && packet.details.role == "administrator" &&
        packet.details.phones?.let { phones ->
            phones.singleOrNull { it.self }?.id == actor && phones.none { it.id == lost.id }
        } == true

    fun issued(offer: InviteReceipt): ProductInvite {
        check(receipt == null)
        return ProductInvite(actor, lost, session, issueUntil, offer)
    }

    override fun toString() = "[private lost phone replacement]"
}

internal fun inviteAfterRevocation(
    confirmed: Boolean, actor: String, lost: ProductPhone, identity: Any, grants: ProductGrants,
    source: P2ReadSnapshot, elapsed: Long,
): ProductInvite? {
    if (!confirmed || lost.self || !lost.revocableBy(source, actor) || !grants.allowsInvites() ||
        !source.productGrants.allowsInvites()) return null
    return ProductInvite(actor, lost, identity, elapsed + 600_000)
}

internal class InviteReceipt(
    private val invitation: ByteArray, val scope: List<String>, val expiresAt: Instant, private val until: Long,
) {
    fun valid(now: Instant, elapsed: Long) = now.isBefore(expiresAt) && elapsed < until && invitation.size == 43 && invitation[0] != 0.toByte()
    fun displayUntil(now: Instant, elapsed: Long): Instant =
        if (valid(now, elapsed)) minOf(expiresAt, now.plusMillis(until - elapsed)) else now
    fun reveal(now: Instant, elapsed: Long): String? =
        if (valid(now, elapsed)) invitation.toString(Charsets.US_ASCII) else null
    fun clear() = invitation.fill(0)
    override fun toString() = "[private viewer invitation]"
}

internal class InviteCandidate(val id: String, val alias: String, val scope: List<String>, val code: String) {
    override fun toString() = "[private viewer identity]"
}

internal sealed interface InviteResult {
    class Issued(val receipt: InviteReceipt) : InviteResult
    class Confirmed(val id: String, val alias: String) : InviteResult {
        fun matches(account: P2ReadSnapshot?): Boolean = account?.action == P2Capability.OVERVIEW &&
            account.rows.isNotEmpty() && account.details.role == "administrator" &&
            account.details.phones?.singleOrNull { it.id == id && !it.self }?.alias == alias
    }
}

private fun JSONObject.viewerScope(): List<String> {
    require(opt("role") == "viewer")
    val ids = getJSONArray("scope")
    require(ids.length() in 1..16)
    val scope = (0 until ids.length()).map { index ->
        (ids.opt(index) as? String)?.takeIf(privateObjectId::matches) ?: error("invalid read scope")
    }
    require(scope == scope.distinct().sorted())
    return scope
}

internal fun readInviteReceipt(frame: JSONObject, request: String, now: Instant, elapsed: Long): InviteReceipt {
    require(frame.keys().asSequence().toSet() == setOf("requestId", "status", "invitation", "expiresUnixMs", "role", "scope"))
    require(frame.opt("requestId") == request && frame.opt("status") == "ok")
    val expires = Instant.ofEpochMilli(frame.opt("expiresUnixMs") as? Long ?: error("invalid invitation deadline"))
    require(expires.isAfter(now) && !expires.isAfter(now.plusSeconds(120)))
    val scope = frame.viewerScope()
    val secret = frame.opt("invitation") as? String ?: error("invalid invitation")
    require(validInvitation(secret))
    return InviteReceipt(secret.toByteArray(Charsets.US_ASCII), scope, expires,
        elapsed + Duration.between(now, expires).toMillis())
}

internal fun ProductInvite.requestFrame(request: String, code: String?): JSONObject {
    require(privateObjectId.matches(request) && !lost.self && fullDeviceId.matches(lost.id) && lost.id != actor)
    val frame = JSONObject().put("requestId", request).put("action", action).put("deviceId", lost.id)
    if (receipt == null) require(code == null)
    else {
        require(code != null && inviteConfirmationCode.matches(code))
        frame.put("confirmationCode", code)
    }
    return frame
}

internal fun readInviteChallenge(
    frame: JSONObject, request: String, router: String, invite: ProductInvite, code: String?, now: Instant, elapsed: Long,
): Pair<ProductRevokeChallenge, InviteCandidate?> {
    val actor = invite.actor
    val target = invite.lost.id
    require(!invite.lost.self && actor != target && invite.valid(now, elapsed))
    val receipt = invite.receipt
    if (receipt == null) {
        require(code == null)
        return readDeviceChallenge(frame, request, router, actor, target, now,
            "wayfinder-product-device-invite-v1") to null
    }
    require(code != null && inviteConfirmationCode.matches(code))
    val id = frame.opt("newDeviceId") as? String ?: error("invalid phone")
    val alias = frame.opt("alias") as? String ?: error("invalid alias")
    val scope = frame.viewerScope()
    require(fullDeviceId.matches(id) && id != target && id != actor && validDeviceAlias(alias) &&
        alias.encodeToByteArray(throwOnInvalidSequence = true).isNotEmpty() && scope == receipt.scope)
    val challenge = readDeviceChallenge(frame, request, router, actor, target, now,
        "wayfinder-product-device-confirm-invite-v1",
        listOf(id, alias, "viewer", scope.joinToString("|"), code), setOf("newDeviceId", "alias", "role", "scope"))
    return challenge to InviteCandidate(id, alias, scope, code)
}

internal fun readInviteConfirmation(frame: JSONObject, request: String, candidate: InviteCandidate): InviteResult.Confirmed {
    require(frame.keys().asSequence().toSet() == setOf("requestId", "status", "newDeviceId") &&
        frame.opt("requestId") == request && frame.opt("status") == "ok" && frame.opt("newDeviceId") == candidate.id)
    return InviteResult.Confirmed(candidate.id, candidate.alias)
}
