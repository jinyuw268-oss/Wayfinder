package org.wayfinder.remote.p0

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Main-thread memory for one confirmed QR. Only the identical browser request may carry it
 * through a foreground transition. No Activity, URI supplied by a callback or saved state owns it.
 */
internal class ProductPairingSession(
    private val scope: CoroutineScope,
    private val clock: () -> Instant = Instant::now,
) {
    private var approved: QrPairing? = null
    private var owner: Any? = null
    private var login: Pending? = null
    private var exchanging = false
    private var expiry: Job? = null
    var deadline by mutableStateOf<Instant?>(null)
        private set

    fun clear() {
        expiry?.cancel()
        expiry = null
        deadline = null
        approved = null
        owner = null
        login = null
        exchanging = false
    }

    private fun expireAt(end: Instant) {
        expiry?.cancel()
        deadline = end
        expiry = scope.launch {
            while (deadline == end) {
                val left = Duration.between(clock(), end)
                if (left.isNegative || left.isZero) {
                    clear()
                    break
                }
                delay(left.toMillis().coerceIn(1L, 1_000L))
            }
        }
    }

    fun approve(value: QrPairing, identity: Any?) {
        clear()
        if (!value.expires.isAfter(clock())) return
        approved = value
        owner = identity
        expireAt(value.expires)
    }

    fun browserStarted(pending: Pending) {
        val value = approved ?: return
        val now = clock()
        if (owner != null || login != null || value.binding != pending.binding ||
            !value.expires.isAfter(now) || !pending.expiresAt.isAfter(now)) return clear()
        login = pending
        expireAt(minOf(value.expires, pending.expiresAt))
    }

    fun leaveForeground(pending: Pending?, binding: Binding?, client: String, locked: Boolean, signedIn: Boolean) {
        if (locked || signedIn || exchanging || pending == null || pending !== login ||
            !productPendingLoginDraft(pending, clock()).let { it != null && it.matches(binding, client) } ||
            approved?.binding != binding || deadline?.isAfter(clock()) != true) clear()
    }

    /** Called after the local pending request, callback address and state have all been checked. */
    fun acceptingCallback(pending: Pending) {
        if (pending !== login || exchanging || deadline?.isAfter(clock()) != true) return clear()
        exchanging = true
    }

    fun returnedWithoutCallback(): Boolean {
        if (login == null || exchanging) return false
        clear()
        return true
    }

    fun failed(pending: Pending) {
        if (login === pending) clear()
    }

    fun authenticated(pending: Pending, identity: Any) {
        if (login !== pending) return
        val value = approved
        if (!exchanging || value == null || value.binding != pending.binding ||
            deadline?.isAfter(clock()) != true) return clear()
        login = null
        exchanging = false
        owner = identity
        expireAt(value.expires)
    }

    fun availableUntil(binding: Binding?, identity: Any?): Instant? = deadline?.takeIf {
        login == null && approved?.binding == binding && owner === identity && it.isAfter(clock())
    }

    fun consume(binding: Binding, identity: Any?): String? {
        val invitation = if (availableUntil(binding, identity) != null) approved?.invitation else null
        clear()
        return invitation
    }
}
