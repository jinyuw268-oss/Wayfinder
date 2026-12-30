package org.wayfinder.remote.p0

import android.content.Context
import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.edit
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.wayfinder.remote.p0.ui.v1.WfNoticeContent
import org.wayfinder.remote.p0.ui.v1.WfNoticeId
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance

internal class ProductWorkspaceEnvironment(context: Context) {
    private val app = context.applicationContext
    private val appearance = app.getSharedPreferences("wayfinder_appearance", Context.MODE_PRIVATE)
    private val lock = app.getSharedPreferences("wayfinder_app_lock_v1", Context.MODE_PRIVATE)
    val connectionPreferences = app.getSharedPreferences("wayfinder_connection_v1", Context.MODE_PRIVATE)
    // The lock must fail closed if synchronous persistence fails. The Unit-returning edit helper discards that result.
    val appLock = ProductAppLock({ lock.getBoolean("locked", false) }, ::persistLock)
    private fun persistLock(locked: Boolean): Boolean {
        val writer = lock.edit()
        writer.putBoolean("locked", locked)
        return writer.commit()
    }

    fun initialMode() = WfV1Appearance.entries.firstOrNull { it.name == appearance.getString("mode", "") }
        ?: WfV1Appearance.SYSTEM

    fun saveMode(mode: WfV1Appearance) = appearance.edit { putString("mode", mode.name) }

    fun initialReducedMotion() = appearance.getBoolean("reduce_motion", false)

    fun saveReducedMotion(enabled: Boolean) = appearance.edit { putBoolean("reduce_motion", enabled) }

    fun reader(
        session: ProductSession, credentials: ProductSessionCredentials, current: () -> Boolean,
        client: SnapshotClient,
    ) = ProductReadRepository(current, SystemClock::elapsedRealtime,
        inspect = { live ->
            client.inspectProductAuthority(session.binding, credentials.freshToken(session), ProductRuntime.keys,
                live, SystemClock::elapsedRealtime)
        },
        fetch = { action, before, live ->
            client.queryTyped(session.binding, credentials.freshToken(session), ProductRuntime.keys,
                action, "catalog", live, before)
        })

    suspend fun notices(id: WfNoticeId): List<String> = withContext(Dispatchers.IO) {
        runCatching {
            app.assets.open("notices/${id.asset}.txt").bufferedReader().use { it.readText() }.chunked(2400)
        }.getOrDefault(emptyList())
    }

    suspend fun fingerprint(): String? = withContext(Dispatchers.IO) {
        runCatching { ProductRuntime.keys.existingPublic()?.let { sha256(it).hex() } }.getOrNull()
    }
}

/** The public notices have a fixed allowlist and no path supplied by the user. */
internal class ProductNoticeReader {
    var content by mutableStateOf(WfNoticeContent())
        private set
    private var active: Job? = null

    fun clear() {
        active?.cancel()
        active = null
        content = WfNoticeContent()
    }

    fun select(scope: CoroutineScope, id: WfNoticeId?, read: suspend (WfNoticeId) -> List<String>) {
        clear()
        if (id == null) return
        val pending = WfNoticeContent(id, loading = true)
        content = pending
        active = scope.launch {
            val rows = read(id)
            if (content === pending) content = WfNoticeContent(id, paragraphs = rows)
        }
    }
}

/** One fixed-target diagnostic exchange, tied to the active foreground proof. */
internal fun productDiagnosticBinding(
    proof: ProductAuthorityLease, session: ProductSession,
    current: () -> Boolean, token: (ProductSession) -> Token, newClient: () -> SnapshotClient,
): ActiveDiagnosticUiBinding? {
    val offer = proof.diagnostic ?: return null
    val epoch = ProductRuntime.epoch.get()
    fun active() = current() && ProductRuntime.session === session && ProductRuntime.epoch.get() == epoch &&
        proof.valid(SystemClock.elapsedRealtime())
    val latest = { offer.grant(proof.deadlineElapsedMs).takeIf { active() } }
    val service = IntegratedActiveDiagnosticService(offer, latest, SystemClock::elapsedRealtime, Instant::now) { exact, id ->
        suspendCancellableCoroutine { waiting ->
            val owned = newClient()
            val future = ProductRuntime.io.submit {
                val result = if (!waiting.isActive || !active()) null else runCatching {
                    owned.measureFixedDiagnostic(session.binding, token(session), ProductRuntime.keys, exact, id) {
                        waiting.isActive && active()
                    }
                }.getOrNull()
                if (waiting.isActive) waiting.resumeWith(Result.success(result?.takeIf { active() }))
            }
            waiting.invokeOnCancellation {
                owned.cancel()
                future.cancel(true)
            }
        }
    }
    return ActiveDiagnosticUiBinding(latest, service)
}
