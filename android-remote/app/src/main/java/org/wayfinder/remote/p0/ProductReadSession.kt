package org.wayfinder.remote.p0

import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch

internal class RenewedPages(val pages: Map<P2Capability, P2ReadSnapshot>, val startingGaps: ProductWatchGaps)

internal data class ProductRenewalTick(val renew: Boolean, val delayMs: Long)

internal fun productRenewalTick(remaining: Long, retry: Boolean, running: Boolean): ProductRenewalTick {
    if (remaining <= 0) return ProductRenewalTick(false, 0)
    val due = remaining <= 20_000L || retry
    return ProductRenewalTick(due && !running,
        if (due || running) minOf(remaining, 4_000L) else remaining - 20_000L)
}

/** Session-local state belongs to the foreground lifecycle. Never retained across a recreated host. */
internal class ProductReadSession {
    val connection = ConnectionFields()
    val strict = StrictSession()
    val maintenance = MaintenanceSession()
    val device = mutableStateOf(ProductDeviceDisplay())
    val draftNotice = mutableStateOf<String?>(null)
    val watching = mutableStateOf(false)
    var presentationKey by mutableStateOf(Any())
        private set
    val status = mutableStateOf("")
    val proof = mutableStateOf<ProductAuthorityLease?>(null)
    val panel = mutableStateOf(P0StatusPanel())
    val pages = mutableStateOf<Map<P2Capability, P2ReadSnapshot>>(emptyMap())
    val gaps = mutableStateOf(ProductWatchGaps())
    val renewalGap = mutableStateOf<ProductReadGap?>(null)
    val failure = mutableStateOf("")
    val staged = mutableStateOf<RenewedPages?>(null)
    val busy = mutableStateOf(false)
    val locked = mutableStateOf(false)
    val invite = mutableStateOf<ProductInvite?>(null)
    var renewing = false
    var diagnostic by mutableStateOf<ActiveDiagnosticUiBinding?>(null)
        private set
    var fingerprint by mutableStateOf<String?>(null)
        private set
    val notices = ProductNoticeReader()
    val interruption get() = productReadGap(gaps.value.reason, renewalGap.value)

    fun replaceProof(value: ProductAuthorityLease?, release: () -> Unit = {}) {
        if (proof.value === value) return
        if (proof.value != null) release()
        diagnostic = null
        fingerprint = null
        notices.clear()
        presentationKey = Any()
        proof.value = value
    }

    var displayTick by mutableLongStateOf(0L)
        private set

    /** Invalidate projected controls at evidence and operation boundaries without issuing a read. */
    fun observeDeadlines(scope: CoroutineScope, deadlines: () -> List<Instant>) {
        scope.launch {
            snapshotFlow { deadlines().distinct().sorted() }.collectLatest { schedule ->
                for (deadline in schedule) {
                    while (true) {
                        val left = Duration.between(Instant.now(), deadline)
                        if (left.isNegative || left.isZero) break
                        delay(left.toMillis().coerceAtLeast(1L))
                    }
                    displayTick++
                }
            }
        }
    }

    fun observe(
        scope: CoroutineScope, renew: () -> Unit, expire: () -> Unit, restore: () -> Unit,
        replace: (RenewedPages) -> Unit, refresh: (ProductSession, Token) -> Unit, expirePair: () -> Unit,
        expireLogin: (ProductSession) -> Unit,
        clearInvite: (expired: Boolean) -> Unit, publicFingerprint: suspend () -> String?,
        diagnosticBinding: (ProductAuthorityLease, ProductSession) -> ActiveDiagnosticUiBinding?,
    ) {
        scope.launch {
            snapshotFlow { proof.value }.collectLatest { lease ->
                if (lease == null) return@collectLatest
                while (proof.value === lease) {
                    val remaining = lease.deadlineElapsedMs - SystemClock.elapsedRealtime()
                    val tick = productRenewalTick(remaining, failure.value.isNotEmpty(), renewing)
                    if (tick.delayMs <= 0) {
                        expire()
                        break
                    }
                    if (tick.renew) renew()
                    delay(tick.delayMs)
                }
            }
        }
        scope.launch {
            snapshotFlow { locked.value }.collectLatest { if (!it) restore() }
        }
        scope.launch {
            snapshotFlow { staged.value?.takeUnless { busy.value } }.collectLatest { batch ->
                if (batch != null && batch === staged.value && !busy.value) {
                    staged.value = null
                    replace(batch)
                }
            }
        }
        scope.launch {
            snapshotFlow { invite.value }.collectLatest { invitation ->
                if (invitation == null) return@collectLatest
                while (invitation.valid(Instant.now(), SystemClock.elapsedRealtime())) delay(500)
                if (invite.value === invitation) clearInvite(true)
            }
        }
        scope.launch {
            snapshotFlow { Triple(proof.value, invite.value, pages.value[P2Capability.OVERVIEW]) }
                .collectLatest { (lease, invitation, account) ->
                    if (lease == null || invitation == null || invitation !== invite.value) return@collectLatest
                    val identity = ProductRuntime.session?.recoveryPresentationIdentity
                    if (identity == null || account == null || !invitation.allowed(identity, lease.grants, account,
                            Instant.now(), SystemClock.elapsedRealtime())) clearInvite(false)
                }
        }
        scope.launch {
            ProductRuntime.sessions.collectLatest { session ->
                if (session == null) return@collectLatest
                snapshotFlow { session.awaitingApprovalUntil }.collectLatest wait@{ deadline ->
                    if (deadline == null) return@wait
                    delay((deadline.toEpochMilli() - Instant.now().toEpochMilli()).coerceAtLeast(0) + 1)
                    if (ProductRuntime.session === session && session.awaitingApprovalUntil == deadline) {
                        session.awaitingApprovalUntil = null
                        expirePair()
                    }
                }
            }
        }
        scope.launch {
            ProductRuntime.sessions.collectLatest { session ->
                if (session == null) return@collectLatest
                snapshotFlow { session.signInRequired to session.token.takeUnless { locked.value } }.collectLatest rotate@{ (expired, token) ->
                    if (expired) {
                        if (ProductRuntime.session === session) expireLogin(session)
                        return@rotate
                    }
                    if (token?.refresh == null) return@rotate
                    while (ProductRuntime.session === session && session.token === token && !session.signInRequired && !locked.value) {
                        delay(session.refreshSchedule.backgroundDelay(Instant.now()))
                        if (ProductRuntime.session === session && session.token === token) refresh(session, token)
                    }
                }
            }
        }
        scope.launch {
            ProductRuntime.sessions.collectLatest { session ->
                diagnostic = null
                fingerprint = null
                if (session == null) return@collectLatest
                snapshotFlow { proof.value }.collectLatest identify@{ lease ->
                    if (lease == null) return@identify
                    diagnostic = diagnosticBinding(lease, session)
                    val actor = publicFingerprint()
                    if (ProductRuntime.session === session && proof.value === lease && !locked.value &&
                        lease.valid(SystemClock.elapsedRealtime())) fingerprint = actor
                }
            }
        }
    }
}

internal data class ProductDeviceDisplay(
    val canConfirm: Boolean = false,
    val strictStored: Boolean = false,
    val strictRecent: Boolean = false,
    val strictAvailable: Boolean = false,
    val maintenanceRecent: Boolean = false,
    val maintenanceAvailable: Boolean = false,
)

internal fun P3Action.canArmFeedback() = this == P3Action.APPLY || this == P3Action.CONFIRM || this == P3Action.ROLLBACK

internal fun ProductWriteStep.canArmFeedback() = this == ProductWriteStep.TRIAL ||
    this == ProductWriteStep.CONFIRM || this == ProductWriteStep.ABORT
