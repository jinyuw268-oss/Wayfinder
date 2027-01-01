package org.wayfinder.remote.p0

import java.net.URI
import java.nio.ByteBuffer
import java.nio.CharBuffer
import java.time.Instant

private const val LOCATOR_PREFIX = "WAYFINDER-SETUP/1:"
private const val LOCATOR_PORT = ":24877"
private val setupIPv4 = Regex("[0-9]{1,3}(?:[.][0-9]{1,3}){3}")
private val setupHostLabel = Regex("[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
private val deviceAuthorization = Regex(
    "https://dash[.]cloudflare[.]com/oauth2/device(?:/verify)?[?]user_code=([A-Za-z0-9_-]{6,32})"
)

/** A public LAN hint. No account, link, credential or trust decision can be carried by this QR. */
internal class SetupLocator private constructor(val encoded: String) {
    override fun toString() = "[local setup address]"

    companion object {
        fun parse(value: String): SetupLocator? {
            if (value.length !in 28..48 || !value.startsWith(LOCATOR_PREFIX) || !value.endsWith(LOCATOR_PORT))
                return null
            val ip = value.removePrefix(LOCATOR_PREFIX).removeSuffix(LOCATOR_PORT)
            if (!setupIPv4.matches(ip)) return null
            val octets = ip.split('.').map { part ->
                part.toInt().takeIf { it <= 255 && it.toString() == part } ?: return null
            }
            if (octets[0] != 10 && !(octets[0] == 172 && octets[1] in 16..31) &&
                !(octets[0] == 192 && octets[1] == 168)) return null
            return SetupLocator(value)
        }
    }
}

/** No normalization or password String. Reject truncated, malformed or NUL-containing UTF-8. */
internal fun setupSecret(value: CharSequence): ByteArray? {
    if (value.length !in 1..256 || '\u0000' in value) return null
    val buffer = ByteBuffer.allocate(256)
    return try {
        val encoder = Charsets.UTF_8.newEncoder()
        if (!encoder.encode(CharBuffer.wrap(value), buffer, true).isUnderflow ||
            !encoder.flush(buffer).isUnderflow) null
        else buffer.array().copyOf(buffer.position())
    } finally {
        buffer.array().fill(0)
    }
}

internal fun setupZone(zone: String): Boolean {
    if (zone.length !in 3..243 || zone.last() == '.') return false
    val labels = zone.split('.')
    return labels.size > 1 && labels.last().any { it in 'a'..'z' } && labels.all(setupHostLabel::matches)
}

internal fun setupEmail(email: String): Boolean {
    if (email.length !in 5..254 || email.count { it == '@' } != 1) return false
    val name = email.substringBefore('@')
    return name.length in 1..64 && name.all { it.code in 33..126 } &&
        setupZone(email.substringAfter('@').lowercase())
}

internal class SetupLink(value: String) {
    val code = requireNotNull(deviceAuthorization.matchEntire(value)).groupValues[1]
    val uri = URI(value)
    override fun toString() = "[Cloudflare authorization]"
}

internal class SetupProfile(
    val binding: Binding, val clientId: String, val scope: List<String>, val maintenance: List<String>,
    val frozen: Boolean,
) {
    val host: String = binding.origin.host
    init {
        require(host.startsWith("wayfinder.") && setupZone(host.removePrefix("wayfinder.")))
        val team = binding.issuer.host
        require(team.endsWith(".cloudflareaccess.com") &&
            setupHostLabel.matches(team.removeSuffix(".cloudflareaccess.com")))
        for (origin in listOf(binding.issuer, binding.origin)) {
            require(origin.rawAuthority == origin.host && (origin.rawPath.isNullOrEmpty() || origin.rawPath == "/"))
        }
        require(clientId.length <= 256 && clientId.all { it.code in 33..126 })
        require(scope.size in 1..64 && scope == scope.distinct().sorted() && scope.all(privateObjectId::matches))
        require(maintenance.size <= 64 && maintenance.distinct().size == maintenance.size &&
            maintenance.all { it.length in 1..128 && it.trim() == it && it.encodeToByteArray(throwOnInvalidSequence = true).isNotEmpty() &&
                it.none { c -> c.isISOControl() || Character.getType(c) == Character.FORMAT.toInt() } })
    }
    /** The verified team root is the only source. No callback, code or URL from a QR is accepted. */
    val authenticatorEnrollment: URI get() = binding.approved(binding.issuer.resolve("/AddMfaDevice"))
    override fun toString() = "[verified router profile]"
}

internal enum class SetupRole { VIEWER, MAINTAINER, ADMINISTRATOR }

internal class SetupPhone(
    val id: String, val alias: String, val role: SetupRole, val registeredAt: Instant, val self: Boolean,
) {
    init {
        require(fullDeviceId.matches(id) && validDeviceAlias(alias))
        alias.encodeToByteArray(throwOnInvalidSequence = true)
    }
    override fun toString() = "[registered phone]"
}

/** Checked before the Keystore signs and again before the local owner can approve. */
internal class SetupPairIntent(val deviceId: String, val scope: List<String>) {
    fun accepts(device: String, requested: List<String>): Boolean = device == deviceId && requested == scope
    override fun toString() = "[confirmed local pairing]"
}
