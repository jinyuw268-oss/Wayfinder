package org.wayfinder.remote.p0

import java.net.URI
import java.time.Instant
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.withContext
import org.wayfinder.remote.p0.ProductRuntime as Runtime

/** The existing Access exchange and the router's signed device challenge stay independent. */
internal interface SetupAccess {
    fun begin(profile: SetupProfile): Pending
    fun redeem(pending: Pending, callback: URI): Token
    fun claim(
        binding: Binding, token: Token, invitation: String, alias: String,
        expected: SetupPairIntent, live: () -> Boolean,
    ): PairReceipt
    fun verify(binding: Binding, token: Token, deviceId: String, live: () -> Boolean)
    fun cancel()
}

private class ProductSetupAccess : SetupAccess {
    private val client = SnapshotClient(Runtime.http)
    override fun begin(profile: SetupProfile) = Runtime.oauth.start(profile.binding, profile.clientId)
    override fun redeem(pending: Pending, callback: URI) = Runtime.oauth.redeem(pending, callback)
    override fun claim(
        binding: Binding, token: Token, invitation: String, alias: String,
        expected: SetupPairIntent, live: () -> Boolean,
    ) = client.pair(binding, token, Runtime.keys, invitation, alias, live, expected)

    override fun verify(binding: Binding, token: Token, deviceId: String, live: () -> Boolean) {
        check(sha256(requireNotNull(Runtime.keys.existingPublic())).hex() == deviceId)
        client.inspectProductAuthority(binding, token, Runtime.keys, live, android.os.SystemClock::elapsedRealtime)
    }

    override fun cancel() = client.cancel()
}

internal class SetupDevice(val id: String, val saved: Binding?) {
    init { require(fullDeviceId.matches(id)) }
    override fun toString() = "[local setup phone]"
}

internal class SetupOwner(
    val current: () -> Boolean, val device: () -> SetupDevice,
    val native: () -> SetupCalls, val access: () -> SetupAccess, val phoneName: String,
)

/** Captures no Activity. Another foreground login or an unbind supersedes this entire attempt. */
internal fun productSetupOwner(vault: DeviceBindingVault, phoneName: String): SetupOwner {
    val epoch = Runtime.epoch.get()
    val signedIn = Runtime.session
    val persisted = Runtime.persistedBinding
    return SetupOwner(
        current = {
            Runtime.epoch.get() == epoch && Runtime.session === signedIn && Runtime.pending == null &&
                Runtime.persistedBinding == persisted
        },
        device = {
            val saved = if (vault.hasSaved()) vault.read(Runtime.keys)?.binding ?: throw SetupFailure(SetupIssue.SAVED)
                else null
            if (persisted && saved == null || saved != null && signedIn != null && signedIn.binding != saved)
                throw SetupFailure(SetupIssue.SAVED)
            val known = saved ?: signedIn?.binding
            val public = if (known == null) Runtime.keys.publicKey()
                else Runtime.keys.existingPublic() ?: throw SetupFailure(SetupIssue.SAVED)
            SetupDevice(sha256(public).hex(), known)
        },
        native = { TrustedSetupNative },
        access = ::ProductSetupAccess,
        phoneName = phoneName,
    )
}

internal class SetupConsent(
    val profile: SetupProfile, val alias: String, val maintain: Boolean, val existing: Boolean,
) {
    init {
        require(!profile.frozen && validDeviceAlias(alias))
        require(!maintain || !existing && profile.maintenance.isNotEmpty())
    }
}

internal class SetupLogin(val request: Pending, val consent: SetupConsent) {
    init {
        require(request.binding == consent.profile.binding &&
            request.requestedClientId == consent.profile.clientId && request.clientId.isNotEmpty())
    }
    override fun toString() = "[private setup sign-in]"
}

/** A redeemed grant has no reason to retain a verifier, browser URI, state or callback. */
internal class SetupGrant(request: Pending, val token: Token) {
    val binding = request.binding
    val metadata = request.metadata
    val clientId = request.clientId
    override fun toString() = "[private setup grant]"
}

internal sealed interface SetupResult {
    class Verified(val grant: SetupGrant) : SetupResult
    class Disconnected(val grant: SetupGrant) : SetupResult
}

private class SetupStages(
    private val io: CoroutineDispatcher, val live: () -> Boolean, private val show: (SetupWork) -> Unit,
) {
    fun checkLive() { if (!live()) throw SetupFailure(SetupIssue.INTERRUPTED) }

    // Publish each stage on the foreground owner before dispatching any I/O.
    suspend fun <T> run(kind: SetupWork, call: () -> T): T {
        checkLive()
        show(kind)
        return withContext(io) {
            checkLive()
            call()
        }
    }
}

/** No invitation is requested during browser login. The one-use deadline covers only machine work. */
internal suspend fun signSetupRequest(
    current: SetupAttempt, login: SetupLogin, callback: URI, io: CoroutineDispatcher,
    live: () -> Boolean, show: (SetupWork) -> Unit,
): SetupResult {
    val stages = SetupStages(io, live, show)
    val grant = stages.run(SetupWork.REDEEM) {
        callbackCode(login.request, callback, Instant.now())
        SetupGrant(login.request, current.access.redeem(login.request, callback))
    }
    return stages.complete(current, login.consent, grant, freshReconnect = null)
}

internal suspend fun resumeSetupRequest(
    current: SetupAttempt, consent: SetupConsent, grant: SetupGrant, io: CoroutineDispatcher,
    live: () -> Boolean, freshReconnect: () -> Boolean, show: (SetupWork) -> Unit,
): SetupResult = SetupStages(io, live, show).complete(current, consent, grant, freshReconnect)

private suspend fun SetupStages.complete(
    current: SetupAttempt, approved: SetupConsent, result: SetupGrant, freshReconnect: (() -> Boolean)?,
): SetupResult {
    checkLive()
    require(approved.profile.binding == result.binding)
    val channel = current.channel
    val access = current.access
    val grant = result.token
    val offer = if (approved.existing) SetupReply.Already else {
        // Only the native transport can report this read-only disconnect. An
        // invalid response, epoch change or any subsequent write is terminal.
        val registered = try {
            run(SetupWork.RECHECK) { current.registered() }
        } catch (lost: SetupReadDisconnected) {
            checkLive()
            if (freshReconnect == null) return SetupResult.Disconnected(result)
            throw lost
        }
        if (registered && freshReconnect != null) throw SetupFailure(SetupIssue.RECONNECT_MISMATCH)
        if (registered) SetupReply.Already else run(SetupWork.BIND) {
            // A long read must not let a continuation outlive its deadline.
            if (freshReconnect?.invoke() == false) throw SetupFailure(SetupIssue.LOGIN_EXPIRED)
            channel.invite(approved.maintain)
        }
    }
    val replyLost = if (offer is SetupReply.Invited) {
        val expected = SetupPairIntent(channel.deviceId, approved.profile.scope)
        val receipt = run(SetupWork.CLAIM) {
            access.claim(approved.profile.binding, grant, offer.invitation, approved.alias, expected, live)
        }
        require(receipt.alias == approved.alias && expected.accepts(receipt.deviceId, receipt.requestedScope))
        run(SetupWork.CONFIRM) { channel.confirm(offer.ref, receipt) } == SetupReply.ConfirmReplyLost
    } else {
        require(offer == SetupReply.Already)
        false
    }
    // Never repeat the write. Only fresh proof with this login and the original device key
    // establishes current access, even if the router's acknowledgement was lost.
    run(SetupWork.CHECK) {
        try {
            access.verify(approved.profile.binding, grant, channel.deviceId, live)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            throw SetupFailure(if (replyLost) SetupIssue.UNCERTAIN else SetupIssue.AUTHORITY)
        }
    }
    checkLive()
    return SetupResult.Verified(result)
}

/** Native connection and browser exchange for one verification. It cannot be opened a second time. */
internal class SetupAttempt(private val owner: SetupOwner, private val elapsed: () -> Long) {
    private val begin = elapsed()
    private val retired = AtomicBoolean(false)
    private val tunnel = AtomicReference<TrustedSetupChannel?>()
    val access = owner.access()
    private lateinit var phone: SetupDevice
    private var enrollment: Boolean? = null
    val existing get() = checkNotNull(enrollment)
    val id get() = phone.id
    val channel get() = requireNotNull(tunnel.get())

    fun live() = !retired.get() && owner.current() && elapsed() - begin in 0 until 30 * 60_000L

    fun open(locator: SetupLocator, password: ByteArray): SetupReply {
        try {
            check(live())
            phone = owner.device()
            val opened = TrustedSetupChannel(owner.native(), phone.id)
            check(tunnel.compareAndSet(null, opened))
            if (!live()) {
                opened.close(cancel = true)
                throw SetupFailure(SetupIssue.INTERRUPTED)
            }
            val reply = opened.open(locator, password)
            val known = phone.saved
            if (known != null && (reply !is SetupReply.Configured || known != reply.profile.binding)) {
                throw SetupFailure(SetupIssue.SAVED)
            }
            return reply
        } finally { password.fill(0) }
    }

    // A saved connection pins the router, but an earlier login may have ended before approval.
    // Conversely the router may have approved this key before the phone received its receipt.
    fun checkEnrollment(profile: SetupProfile) {
        check(!profile.frozen && enrollment == null)
        if (phone.saved != null && phone.saved != profile.binding) throw SetupFailure(SetupIssue.SAVED)
        enrollment = registered()
    }

    fun registered(): Boolean = try {
        channel.phones().any { it.self }
    } catch (failure: SetupFailure) {
        // This query runs only after authentication. A refusal is not a password failure.
        if (failure.issue == SetupIssue.DENIED) throw SetupFailure(SetupIssue.UNAVAILABLE)
        throw failure
    }

    fun retire(cancel: Boolean, release: (() -> Unit) -> Unit) {
        if (!retired.compareAndSet(false, true)) return
        access.cancel()
        val opened = tunnel.getAndSet(null) ?: return
        release { opened.close(cancel) }
    }
}
