package org.wayfinder.remote.p0

import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.time.Instant
import java.util.Base64
import org.json.JSONObject

internal const val P1_PAIR_SUBPROTOCOL = "wayfinder-pair-v1.1"
private val fingerprintPattern = Regex("[a-f0-9]{64}")
private val pairingOpaque = Regex("[A-Za-z0-9_-]{24,64}")
private val pairingObject = Regex("[A-Za-z0-9_-]{1,64}")

internal fun validDeviceAlias(alias: String): Boolean = validPhoneLabel(alias, 80)

// The router can carry earlier locally registered labels of up to 96 bytes.
// Keep the stricter limit for all new submissions and signed challenges.
internal fun validRegisteredAlias(alias: String): Boolean = validPhoneLabel(alias, 96)

private fun validPhoneLabel(alias: String, limit: Int): Boolean = alias.trim() == alias &&
    alias.none { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() } &&
    runCatching { alias.encodeToByteArray(throwOnInvalidSequence = true).size in 1..limit }.getOrDefault(false)

internal fun validInvitation(secret: String): Boolean {
    if (secret.length != 43 || !pairingOpaque.matches(secret)) return false
    val data = runCatching { Base64.getUrlDecoder().decode(secret) }.getOrNull() ?: return false
    return try { data.size == 32 && data.url64() == secret } finally { data.fill(0) }
}

internal data class P1Claim(
    val ref: String, val nonce: String, val trust: String, val epoch: Long, val deviceId: String,
    val principal: String, val alias: String, val scope: List<String>, val until: String,
) {
    override fun toString(): String = "[private pairing claim]"

    fun verify(invitation: String, expectedDevice: String, expectedAlias: String, now: Instant) {
        require(fingerprintPattern.matches(ref) && ref == sha256(invitation.toByteArray(Charsets.US_ASCII)).hex())
        require(pairingOpaque.matches(nonce) && pairingOpaque.matches(trust) && epoch > 0)
        require(fingerprintPattern.matches(deviceId) && deviceId == expectedDevice && fingerprintPattern.matches(principal))
        require(alias == expectedAlias && validDeviceAlias(alias))
        require(scope.size in 1..64 && scope.sorted() == scope && scope.toSet().size == scope.size &&
            scope.all(pairingObject::matches))
        val expires = Instant.parse(until)
        require(expires.isAfter(now) && !expires.isAfter(now.plusSeconds(125)))
    }

    fun signatureInput(): ByteArray {
        val out = ByteArrayOutputStream()
        val data = DataOutputStream(out)
        data.write("wayfinder-trustprep-pair-v1\u0000".toByteArray(Charsets.UTF_8))
        listOf(ref,nonce,trust,epoch.toString(),deviceId,principal,alias,scope.joinToString("|"),until).forEach {
            val value = it.toByteArray(Charsets.UTF_8)
            data.writeInt(value.size)
            data.write(value)
        }
        return out.toByteArray()
    }

    fun waitingReceipt(result: JSONObject, now: Instant): PairReceipt {
        val expires = Instant.parse(until)
        val code = sha256(signatureInput()).hex().take(8)
        require(result.opt("status") == "awaitingLocalApproval" && result.opt("deviceId") == deviceId &&
            result.opt("confirmationCode") == code && expires.isAfter(now))
        return PairReceipt(code, deviceId, expires, alias, scope)
    }

    companion object {
        fun parse(j: JSONObject): P1Claim {
            require(j.keys().asSequence().toSet() == setOf("ref", "nonce", "trustIdentity", "epoch", "deviceId",
                "principalDigest","alias","scope","until"))
            fun text(k: String) = j.opt(k) as? String ?: error("expected pair text")
            val generation = when(val value = j.opt("epoch")) { is Int -> value.toLong(); is Long -> value; else -> error("expected epoch") }
            val values = j.getJSONArray("scope")
            require(values.length() in 1..64)
            val objects = (0 until values.length()).map { values.opt(it) as? String ?: error("expected object id") }
            return P1Claim(text("ref"),text("nonce"),text("trustIdentity"),generation,text("deviceId"),
                text("principalDigest"),text("alias"),objects,text("until"))
        }
    }
}

internal class PairReceipt(
    val code: String, val deviceId: String, val expiresAt: Instant, val alias: String, requested: List<String>,
) {
    init { require(fingerprintPattern.matches(deviceId)) }
    val shortDevice get() = deviceId.take(12)

    // Preserve the signed request for the local comparison, never an editable form or a grant.
    val requestedScope = requested.toList()
    override fun toString(): String = "[private pairing receipt]"
}
