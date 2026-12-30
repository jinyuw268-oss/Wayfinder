package org.wayfinder.remote.p0

import java.time.Instant
import java.util.Base64

/** Supplied by an authenticated fixed owner session, not by form or QR input. */
internal data class DiagnosticPresenceBinding(
    val scope: ProductActiveProbeScope,
    val session: String,
    val nodeDigest: String,
    val destinationSeal: String,
    val enrolledSpki: String,
) {
    fun usable(): Boolean = scope.valid() && session.matches(id) &&
        nodeDigest.matches(digest) && destinationSeal.matches(digest) &&
        canonicalBase64(enrolledSpki, 160) != null
}

private val id = Regex("[A-Za-z0-9_-]{1,64}")
private val request = Regex("[A-Za-z0-9_-]{16,64}")
private val digest = Regex("[0-9a-f]{64}")
private const val domain = "wayfinder-product-fixed-presence-v1"
private val b64 = Base64.getUrlEncoder().withoutPadding()
internal fun presenceB64(bytes: ByteArray): String = b64.encodeToString(bytes)
internal fun canonicalBase64(raw: String, limit: Int): ByteArray? {
    if (raw.isEmpty() || raw.length > limit || !raw.matches(Regex("[A-Za-z0-9_-]+"))) return null
    return runCatching { Base64.getUrlDecoder().decode(raw) }
        .getOrNull()?.takeIf { b64.encodeToString(it) == raw }
}

internal class DiagnosticPreparedProof private constructor(
    val requestId: String,
    private val exact: DiagnosticPresenceBinding,
    private val bytes: ByteArray,
    private val expiresWall: Instant,
    private val beginElapsed: Long,
    private val wallAtPrepare: Instant,
    private val elapsedLimit: Long,
) {
    private var consumed = false

    fun current(binding: DiagnosticPresenceBinding?, now: Instant, elapsed: Long): Boolean =
        binding == exact && elapsed >= beginElapsed && elapsed - beginElapsed < elapsedLimit &&
            !now.isBefore(wallAtPrepare) && now.isBefore(expiresWall)

    fun take(binding: DiagnosticPresenceBinding?, now: Instant, elapsed: Long): ByteArray? {
        if (consumed || !current(binding, now, elapsed)) return null
        consumed = true
        return bytes.copyOf()
    }

    companion object {
        fun parse(raw: String, offeredExpiry: Instant, binding: DiagnosticPresenceBinding, requestId: String,
                  now: Instant, elapsed: Long): DiagnosticPreparedProof? {
            if (!binding.usable() || !request.matches(requestId) || elapsed < 0 ||
                !offeredExpiry.isAfter(now) || offeredExpiry.isAfter(now.plusSeconds(20))) return null
            val bytes = canonicalBase64(raw, 1100) ?: return null
            if (bytes.any { (it.toInt() and 255) > 127 }) return null
            val sections = bytes.toString(Charsets.US_ASCII).split('\u0000')
            val s = binding.scope
            if (sections.size != 13 || sections.take(11) != listOf(domain,binding.session,s.routerId,s.principalDigest,
                    s.deviceId,s.generation.toString(),s.profileRevision.toString(),s.targetId,requestId,
                    binding.nodeDigest,binding.destinationSeal) ||
                sections[11] != offeredExpiry.toEpochMilli().toString() ||
                canonicalBase64(sections[12], 43)?.size != 32) return null
            return DiagnosticPreparedProof(requestId,binding,bytes,offeredExpiry,elapsed,now,
                offeredExpiry.toEpochMilli() - now.toEpochMilli())
        }
    }
}
