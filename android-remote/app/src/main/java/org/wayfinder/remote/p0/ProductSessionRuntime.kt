package org.wayfinder.remote.p0

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Instant
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import okhttp3.OkHttpClient

internal enum class ConnectionAfterRefusal { KEEP_OTHER, WAIT_FOR_USER, REQUIRE_UNBIND }

internal class ProductSession(
    val binding: Binding, token: Token, val metadata: Metadata, val clientId: String, val storage: SavedConnections.Session,
    private val mayKeepLogin: Boolean, private val restoredAt: Long? = null,
) {
    // A different router owns the local connection until this login has successfully replaced it.
    private val ownsConnection get() = mayKeepLogin || storage.saved
    var token by mutableStateOf(token)
        private set
    val refreshSchedule = TokenRefreshSchedule(token, Instant.now())
    // The login service or the access check refused this session; only a new sign-in helps.
    var signInRequired by mutableStateOf(false)
        private set
    // Opaque local identity marker, not the session token or a persisted identifier.
    val recoveryPresentationIdentity = Any()
    // Keep only the deadline across a background transition. Replacing the session drops it.
    var awaitingApprovalUntil by mutableStateOf<Instant?>(null)

    /** Only an in-flight vault restore can be picked up by a recreated, still empty Activity. */
    fun restoredFor(epoch: Long) = restoredAt == epoch && storage.saved && !signInRequired

    fun retire(kind: FailureKind): ConnectionAfterRefusal {
        require(kind == FailureKind.REVOKED || kind == FailureKind.FROZEN || kind == FailureKind.ACCESS_REJECTED)
        signInRequired = true
        return when {
            !ownsConnection -> ConnectionAfterRefusal.KEEP_OTHER
            kind == FailureKind.REVOKED -> ConnectionAfterRefusal.REQUIRE_UNBIND
            else -> ConnectionAfterRefusal.WAIT_FOR_USER
        }
    }

    // Workers serialize rotations. The UI must be able to retire the session during a network call.
    @Synchronized fun acquireToken(
        current: () -> Boolean, rotate: (Token) -> Token, remember: () -> Unit, force: Boolean = false,
    ): Token {
        fun checkSession() {
            if (!current()) throw LoginFailure(FailureLabel.SESSION_CANCELED)
            if (signInRequired) throw LoginFailure(FailureLabel.LOGIN_REJECTED, FailureKind.ACCESS_REJECTED)
        }
        checkSession()
        val previous = token
        val next = try {
            if (force) rotate(previous).also { refreshSchedule.rotated(it, Instant.now()) }
            else refreshSchedule.usable(previous, Instant::now, rotate)
        } catch (failure: LoginFailure) {
            if (signInNeeded(failure) && current()) signInRequired = true
            throw failure
        }
        checkSession()
        if (next !== previous) {
            token = next
            remember()
            checkSession()
        }
        return next
    }
}
internal object ProductRuntime {
    val io = Executors.newSingleThreadExecutor()
    // Keeps the session usable while the io thread is busy with a long exchange.
    val renewal = Executors.newSingleThreadExecutor()
    val epoch = AtomicLong()
    val keys = DeviceKeys()
    val http = OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
        .retryOnConnectionFailure(false).connectTimeout(8,TimeUnit.SECONDS)
        .callTimeout(20,TimeUnit.SECONDS).build()
    val oauth = OAuth(http)
    val savedConnections = SavedConnections()
    var persistedBinding by mutableStateOf(false)
    @Volatile var pending: Pending? = null
    private val current = MutableStateFlow<ProductSession?>(null)
    val sessions = current.asStateFlow()
    var session: ProductSession?
        get() = current.value
        set(value) { current.value = value }
    val pairing = ProductPairingSession(CoroutineScope(Dispatchers.Main.immediate))
    // A saved connection is reopened by itself at most once per process. Main thread only.
    var reopened = false

    fun installSession(ticket: Long, value: ProductSession?) = synchronized(this) {
        if (epoch.get() == ticket) session = value
    }

    fun invalidateLoginForEdit() = synchronized(this) {
        val hadLogin = pending != null || session != null
        epoch.incrementAndGet()
        pending = null
        pairing.clear()
        session = null
        hadLogin
    }
}

/** Uses a process-wide session rotation lock. No Activity or view is retained by the session. */
internal class ProductSessionCredentials(private val bindingVault: DeviceBindingVault) {
    // Background threads only. Serialized so that a rotating refresh token is used once.
    fun freshToken(session: ProductSession): Token = acquire(session, force = false)

    fun renewToken(session: ProductSession): Token = acquire(session, force = true)

    private fun acquire(session: ProductSession, force: Boolean) = session.acquireToken(
        current = { ProductRuntime.session === session },
        rotate = { ProductRuntime.oauth.refresh(session.metadata, session.clientId, it) },
        remember = { rememberRotatedToken(session) },
        force = force,
    )

    fun rememberRotatedToken(session: ProductSession) {
        session.storage.writeBack({ ProductRuntime.session === session && !session.signInRequired }) { wanted ->
            runCatching { storeCurrentToken(session, wanted) }
        }
    }

    // Called under the session's rotation lock on a worker, always reading the latest grant.
    fun storeCurrentToken(session: ProductSession, wanted: () -> Boolean) {
        val refresh = requireNotNull(session.token.refresh)
        bindingVault.save(ProductRuntime.keys, SavedRemoteBinding(session.binding, session.metadata, session.clientId,
            refresh, Instant.now()), wanted)
    }
}
