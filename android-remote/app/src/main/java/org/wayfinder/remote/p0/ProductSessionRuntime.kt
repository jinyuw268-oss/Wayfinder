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

internal class ProductSession(
    val binding: Binding, token: Token, val metadata: Metadata, val clientId: String, val storage: SavedConnections.Session,
) {
    var token by mutableStateOf(token)
    val refreshSchedule = TokenRefreshSchedule(token, Instant.now())
    // The login service or the access check refused this session; only a new sign-in helps.
    var signInRequired by mutableStateOf(false)
    // Opaque local identity marker, not the session token or a persisted identifier.
    val recoveryPresentationIdentity = Any()
    // Keep only the deadline across a background transition. Replacing the session drops it.
    var awaitingApprovalUntil by mutableStateOf<Instant?>(null)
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
    // The authorized workspace was open when the app left the foreground. Survives a recreated activity.
    var recheckOnReturn = false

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
    fun freshToken(session: ProductSession): Token = synchronized(session) {
        val current = session.token
        val next = try {
            session.refreshSchedule.usable(current, Instant::now) {
                ProductRuntime.oauth.refresh(session.metadata, session.clientId, it)
            }
        } catch (failure: LoginFailure) {
            if (signInNeeded(failure)) session.signInRequired = true
            throw failure
        }
        if (next !== current) {
            session.token = next
            rememberRotatedToken(session)
        }
        next
    }

    fun rememberRotatedToken(session: ProductSession) {
        session.storage.writeBack({ ProductRuntime.session === session }) { wanted ->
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
