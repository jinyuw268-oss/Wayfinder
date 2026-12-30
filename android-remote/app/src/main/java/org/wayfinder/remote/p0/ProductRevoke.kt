package org.wayfinder.remote.p0

import java.time.Instant
import org.json.JSONObject

internal const val PRODUCT_DEVICE_PROTOCOL = "wayfinder-device-v1.1"

internal class ProductRevokeChallenge(
    private val statement: String, val nonce:String, val expiresAt:Instant,
) {
    fun signingBytes() = statement.toByteArray(Charsets.UTF_8)
}

internal fun readRevokeChallenge(
    frame:JSONObject, request:String, router:String, actor:String, target:String, now:Instant,
):ProductRevokeChallenge = readDeviceChallenge(frame, request, router, actor, target, now,
    "wayfinder-product-device-revoke-v1")

internal fun readDeviceChallenge(
    frame: JSONObject, request: String, router: String, actor: String, target: String, now: Instant,
    purpose: String, extra: List<String> = emptyList(), fields: Set<String> = emptySet(),
): ProductRevokeChallenge {
    require(frame.keys().asSequence().toSet() == setOf("requestId","challengeId","expiresUnixMs","statement") + fields)
    require(frame.opt("requestId")==request && privateObjectId.matches(request) &&
        router.isNotBlank() && router.none { it.isISOControl() } &&
        fullDeviceId.matches(actor) && fullDeviceId.matches(target))
    val nonce=frame.opt("challengeId") as? String ?: error("invalid challenge")
    require(nonce.length==32 && privateObjectId.matches(nonce))
    val millis=frame.opt("expiresUnixMs") as? Long ?: error("invalid deadline")
    val expires=Instant.ofEpochMilli(millis)
    val lifetime = if (purpose == "wayfinder-product-device-revoke-v1") 35L else 30L
    require(expires.isAfter(now) && !expires.isAfter(now.plusSeconds(lifetime)))
    val expected = (listOf(purpose, router, actor, request, target) + extra +
        listOf(nonce, millis.toString())).joinToString("\n")
    require(frame.opt("statement")==expected)
    return ProductRevokeChallenge(expected,nonce,expires)
}
