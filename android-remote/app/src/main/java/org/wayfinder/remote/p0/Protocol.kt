package org.wayfinder.remote.p0

import java.io.DataOutputStream
import java.io.ByteArrayOutputStream
import java.net.URI
import java.security.MessageDigest
import java.time.Instant
import java.util.Base64

internal const val SESSION_PATH = "/api/wayfinder/v1/remote/session"
internal const val CALLBACK = BuildConfig.APPLICATION_ID + "://access/callback"
internal const val MAX_FRAME = 256 * 1024
private val objectId = Regex("[A-Za-z0-9_-]{1,64}")
private val hash = Regex("[a-f0-9]{64}")
private val opaqueId = Regex("[A-Za-z0-9_-]{16,64}")

internal data class Binding(val origin: URI, val issuer: URI, val routerId: String, val pin: String) {
    init {
        checkOrigin(origin)
        checkHttps(issuer)
        require(issuer.rawQuery == null)
        require(objectId.matches(routerId))
        require(hash.matches(pin))
    }
    val resource: URI get() = origin.resolve(SESSION_PATH)

    fun matchesIssuer(reported: String): Boolean {
        if (reported == issuer.toString()) return true
        // Cloudflare also documents a bare team hostname in OAuth metadata.
        // This is only a textual alias for the exact configured HTTPS team origin.
        return reported == issuer.host &&
            Regex("[A-Za-z0-9-]+[.]cloudflareaccess[.]com").matches(issuer.host) &&
            (issuer.rawPath.isNullOrEmpty() || issuer.rawPath == "/")
    }

    fun oauthResource(url: URI): URI {
        checkHttps(url)
        require(url.host.equals(origin.host, ignoreCase = true) && url.rawQuery == null)
        require(url.rawPath.isNullOrEmpty() || url.rawPath == "/" || url.rawPath == SESSION_PATH)
        return url
    }

    fun approved(url: URI): URI {
        checkHttps(url)
        require(url.host.equals(origin.host, ignoreCase = true) ||
            url.host.equals(issuer.host, ignoreCase = true))
        return url
    }
}

private fun checkOrigin(u: URI) {
    checkHttps(u)
    require(u.rawQuery == null && (u.rawPath.isNullOrEmpty() || u.rawPath == "/"))
}

private fun checkHttps(u: URI) {
    require(u.scheme == "https" && u.host != null && u.rawUserInfo == null &&
        u.rawFragment == null && (u.port == -1 || u.port == 443))
}

internal data class Challenge(
    val routerId: String, val deviceId: String, val sessionId: String, val identityHash: String,
    val nonce: String, val expiresAt: String
) {
    fun check(binding: Binding, expectedId: String, now: Instant) {
        require(routerId == binding.routerId && deviceId == expectedId && objectId.matches(routerId))
        require(hash.matches(deviceId) && hash.matches(identityHash))
        require(opaqueId.matches(sessionId) && opaqueId.matches(nonce))
        val exp = Instant.parse(expiresAt)
        require(exp.isAfter(now) && !exp.isAfter(now.plusSeconds(60)))
    }

    fun signatureInput(): ByteArray {
        val out = ByteArrayOutputStream()
        val data = DataOutputStream(out)
        data.write("wayfinder-remote-proof-v1\u0000".toByteArray(Charsets.UTF_8))
        listOf(routerId, deviceId, sessionId, identityHash, nonce, expiresAt).forEach {
            val encoded = it.toByteArray(Charsets.UTF_8)
            data.writeInt(encoded.size)
            data.write(encoded)
        }
        return out.toByteArray()
    }
}

internal fun sha256(value: ByteArray): ByteArray = MessageDigest.getInstance("SHA-256").digest(value)
internal fun ByteArray.hex(): String = joinToString("") { (it.toInt() and 0xff).toString(16).padStart(2, '0') }
internal fun ByteArray.url64(): String = Base64.getUrlEncoder().withoutPadding().encodeToString(this)
