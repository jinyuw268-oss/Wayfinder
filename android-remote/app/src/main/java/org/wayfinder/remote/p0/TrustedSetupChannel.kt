package org.wayfinder.remote.p0

import java.net.URI
import java.security.SecureRandom
import java.time.Instant
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import org.json.JSONArray
import org.json.JSONObject

internal interface SetupCalls {
    fun exchange(request: ByteArray, secret: ByteArray): ByteArray
    fun close(handle: Long)
}

/** Loaded only on a product setup request. The native library owns TLS and OPAQUE. */
internal object TrustedSetupNative : SetupCalls {
    init { System.loadLibrary("wayfinder_setup") }
    external override fun exchange(request: ByteArray, secret: ByteArray): ByteArray
    external override fun close(handle: Long)
}

internal enum class SetupIssue {
    INVALID, NETWORK, DENIED, EXPIRED, UNAVAILABLE, CONFLICT, UNSUPPORTED, BUSY,
    SAVED, ACCESS, BROWSER, INTERRUPTED, UNCERTAIN, REVOKE_UNKNOWN, AUTHORITY,
    REQUEST_REFUSED, LOGIN_EXPIRED, LOGIN_REJECTED, LOGIN_SERVICE, LOGIN_RESPONSE,
    RECONNECT, RECONNECT_MISMATCH, RECHECK_EXPIRED, RECHECK_NETWORK, RECHECK_PAUSED,
    LOGIN_INTERRUPTED, LOCAL_INTERRUPTED, INVITE_INTERRUPTED, CLAIM_INTERRUPTED, CLAIM_EXPIRED,
    CF_AUTH, CF_ACCOUNT_MFA, CF_ACCOUNT, CF_FREE, CF_LOGIN_MFA, CF_LAUNCHER, CF_ZONE, CF_CLOUD, CF_INSTALL, CF_CLEANUP,
}

internal class SetupFailure(val issue: SetupIssue) : Exception()
internal class SetupReadDisconnected : Exception()

internal sealed interface SetupReply {
    data object Available : SetupReply
    data object Working : SetupReply
    class Authorize(val link: SetupLink) : SetupReply
    class Choose(val zones: List<String>, val email: String) : SetupReply
    class Configured(val profile: SetupProfile) : SetupReply
    class Phones(val values: List<SetupPhone>) : SetupReply
    class Invited(val invitation: String, val ref: String) : SetupReply {
        override fun toString() = "[single-use setup invitation]"
    }
    data object Already : SetupReply
    sealed interface Confirmation : SetupReply
    data object Bound : Confirmation
    data object ConfirmReplyLost : Confirmation
}

private fun JSONObject.exact(vararg names: String) = require(keys().asSequence().toSet() == names.toSet())
private fun JSONObject.text(name: String) = opt(name) as? String ?: error("invalid setup value")
private fun JSONObject.strings(name: String): List<String> {
    val array = opt(name) as? JSONArray ?: error("invalid setup list")
    return (0 until array.length()).map { array.opt(it) as? String ?: error("invalid setup item") }
}

private fun JSONObject.phone(deviceId: String): SetupPhone {
    exact("deviceId", "alias", "role", "registeredAt", "self")
    val id = text("deviceId")
    val local = opt("self") as? Boolean ?: error("invalid phone owner")
    require(local == (id == deviceId))
    val role = SetupRole.entries.single { it.name.lowercase() == text("role") }
    val registered = text("registeredAt")
    require(registered.endsWith("Z"))
    return SetupPhone(id, text("alias"), role, Instant.parse(registered), local)
}

private fun JSONObject.profile(frozen: Boolean): SetupProfile {
    exact("state", "origin", "issuer", "routerId", "pin", "clientId", "role", "scope", "maintenance")
    require(text("role") == "viewer")
    return SetupProfile(
        Binding(URI(text("origin")), URI(text("issuer")), text("routerId"), text("pin")),
        text("clientId"), strings("scope"), strings("maintenance"), frozen,
    )
}

private fun JSONObject.reply(deviceId: String, action: String): SetupReply = when (val state = text("state")) {
    "available" -> { exact("state"); SetupReply.Available }
    "working" -> { exact("state"); SetupReply.Working }
    "authorize" -> {
        exact("state", "url")
        SetupReply.Authorize(SetupLink(text("url")))
    }
    "choose" -> {
        exact("state", "email", "zones")
        val zones = strings("zones")
        val email = text("email")
        require(setupEmail(email) && zones.isNotEmpty() && zones.all(::setupZone) && zones.distinct() == zones)
        SetupReply.Choose(zones, email)
    }
    "ready", "frozen" -> SetupReply.Configured(profile(state == "frozen"))
    "phones" -> {
        exact("state", "phones")
        val phones = opt("phones") as? JSONArray ?: error("invalid setup phones")
        val rows = (0 until phones.length()).map { phones.getJSONObject(it).phone(deviceId) }
        require(rows.distinctBy { it.id }.size == rows.size)
        SetupReply.Phones(rows)
    }
    "invited" -> {
        exact("state", "invitation", "ref")
        val secret = text("invitation")
        val ref = text("ref")
        require(validInvitation(secret))
        val bytes = secret.toByteArray(Charsets.US_ASCII)
        try { require(ref == sha256(bytes).hex()) } finally { bytes.fill(0) }
        SetupReply.Invited(secret, ref)
    }
    "bound" -> { exact("state"); SetupReply.Bound }
    "error" -> {
        exact("state", "reason")
        val reason = text("reason")
        if (reason == "already") SetupReply.Already
        else if (action == "confirm" && reason == "confirm_reply_lost") SetupReply.ConfirmReplyLost
        else if (action == "phones" && reason == "phones_disconnected") throw SetupReadDisconnected()
        else throw SetupFailure(when (reason) {
            "network" -> SetupIssue.NETWORK
            "denied" -> SetupIssue.DENIED
            "expired" -> SetupIssue.EXPIRED
            "unavailable" -> SetupIssue.UNAVAILABLE
            "conflict" -> SetupIssue.CONFLICT
            "unsupported" -> SetupIssue.UNSUPPORTED
            "busy" -> SetupIssue.BUSY
            "authorize" -> SetupIssue.CF_AUTH
            "account_mfa" -> SetupIssue.CF_ACCOUNT_MFA
            "account" -> SetupIssue.CF_ACCOUNT
            "free_required" -> SetupIssue.CF_FREE
            "login_mfa" -> SetupIssue.CF_LOGIN_MFA
            "launcher" -> SetupIssue.CF_LAUNCHER
            "zone" -> SetupIssue.CF_ZONE
            "cloud" -> SetupIssue.CF_CLOUD
            "install" -> SetupIssue.CF_INSTALL
            "cleanup" -> SetupIssue.CF_CLEANUP
            else -> SetupIssue.INVALID
        })
    }
    else -> throw SetupFailure(SetupIssue.INVALID)
}

/**
 * One channel per verification attempt. A concurrent stop can interrupt an
 * exchange, including an open that has not yet published its native handle.
 * Called on IO workers only. Neither the password nor the handle reaches UI state.
 */
internal class TrustedSetupChannel(private val calls: SetupCalls, val deviceId: String) {
    init { require(fullDeviceId.matches(deviceId)) }
    private companion object {
        const val FIRST_HANDLE = 1L shl 52
        const val LIMIT = 1L shl 53
        val random = SecureRandom()

        // The native bridge reserves the lower range for this attempt's cancellable open.
        fun nextOpeningId(): Long {
            var id: Long
            do { id = random.nextLong().ushr(12) } while (id == 0L)
            return id
        }
    }
    // Empty (0) -> opening ID -> native handle. Retirement (-1) is terminal from every state.
    private val handle = AtomicLong(0)
    private val exchanging = AtomicBoolean(false)

    private fun exchange(packet: JSONObject, secret: ByteArray): JSONObject {
        val bytes = packet.toString().toByteArray(Charsets.UTF_8)
        return try { readSetupJson(calls.exchange(bytes, secret)) }
        finally { bytes.fill(0); secret.fill(0) }
    }

    fun open(locator: SetupLocator, secret: ByteArray): SetupReply {
        try {
            val opening = nextOpeningId()
            check(exchanging.compareAndSet(false, true))
            try {
                require(secret.size in 1..256 && 0.toByte() !in secret)
                val packet = JSONObject().put("action", "open").put("locator", locator.encoded).put("deviceId", deviceId)
                    .put("openingId", opening)
                if (!handle.compareAndSet(0L, opening)) throw SetupFailure(SetupIssue.INTERRUPTED)
                val reply = try {
                    exchange(packet, secret)
                } catch (_: Exception) {
                    // Native may already own a live socket. Its handle is unreadable, but
                    // the original opening ID still addresses only this operation.
                    if (handle.compareAndSet(opening, -1L)) calls.close(opening)
                    throw SetupFailure(SetupIssue.INVALID)
                }
                if (reply.has("handle")) {
                    val current = reply.remove("handle") as? Long ?: error("invalid setup session")
                    require(current in FIRST_HANDLE until LIMIT)
                    if (!handle.compareAndSet(opening, current)) {
                        calls.close(current)
                        throw SetupFailure(SetupIssue.INTERRUPTED)
                    }
                }
                val parsed = reply.reply(deviceId, "open")
                require(handle.get() in FIRST_HANDLE until LIMIT &&
                    (parsed is SetupReply.Configured || parsed == SetupReply.Available))
                return parsed
            } finally {
                handle.compareAndSet(opening, -1L)
                exchanging.set(false)
            }
        } finally { secret.fill(0) }
    }

    private fun request(action: String, details: JSONObject.() -> Unit = {}): SetupReply {
        check(exchanging.compareAndSet(false, true))
        try {
            val current = handle.get()
            check(current in FIRST_HANDLE until LIMIT)
            val packet = JSONObject().put("action", action).put("handle", current).apply(details)
            val parsed = exchange(packet, ByteArray(0)).reply(deviceId, action)
            check(current == handle.get())
            return parsed
        } finally { exchanging.set(false) }
    }

    fun start() = request("start")
    fun poll() = request("poll")
    fun select(zone: String, freeConfirmed: Boolean): SetupReply {
        require(freeConfirmed && setupZone(zone))
        return request("select") { put("zone", zone).put("freeConfirmed", freeConfirmed) }
    }

    fun thaw() = (request("thaw") as SetupReply.Configured).profile.also { require(!it.frozen) }
    fun phones() = (request("phones") as SetupReply.Phones).values
    fun revoke(id: String): List<SetupPhone> {
        require(id != deviceId && fullDeviceId.matches(id))
        return (request("revoke") { put("deviceId", id) } as SetupReply.Phones).values.also { list ->
            require(list.none { it.id == id })
        }
    }

    fun invite(maintain: Boolean): SetupReply = request("invite") { put("maintain", maintain) }.also {
        require(it is SetupReply.Invited || it == SetupReply.Already)
    }

    fun confirm(ref: String, receipt: PairReceipt): SetupReply.Confirmation {
        require(fullDeviceId.matches(ref) && receipt.deviceId == deviceId && inviteConfirmationCode.matches(receipt.code))
        if (!Instant.now().isBefore(receipt.expiresAt)) throw SetupFailure(SetupIssue.CLAIM_EXPIRED)
        try {
            val reply = request("confirm") {
                put("ref", ref).put("deviceId", deviceId).put("code", receipt.code)
            }
            require(reply is SetupReply.Confirmation)
            return reply
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // An exception cannot establish whether the confirmation was sent.
            throw SetupFailure(SetupIssue.UNCERTAIN)
        }
    }

    fun close(cancel: Boolean) {
        val current = handle.getAndSet(-1)
        if (current <= 0L) return
        if (current < FIRST_HANDLE) {
            // Never use a global cancel. A delayed close cannot target a later attempt.
            calls.close(current)
            return
        }
        try {
            if (cancel && exchanging.compareAndSet(false, true)) {
                try {
                    exchange(JSONObject().put("action", "cancel").put("handle", current), ByteArray(0))
                } catch (_: Exception) {
                    // The peer can already have expired this session. Always release our local handle.
                }
            }
        } finally { calls.close(current) }
    }
}
