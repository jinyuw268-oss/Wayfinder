package org.wayfinder.remote.p0

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.ViewModel
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfV1Access
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.WfNavigationState

/** A render-only projection, calculated afresh. This value is not stored in a saved-state bundle. */
internal class ProductWorkspaceUiState(
    val access: WfV1Access,
    val surface: ProductBindingSurface,
    val available: Set<P2Capability>,
    val pages: Map<P2Capability, P2ReadSnapshot>,
    val interruption: ProductReadGap?,
    val recoveryNotice: RecoveryAuthorityProjection?,
    val entry: ProductEntry,
    val reducedMotion: Boolean,
)

internal sealed interface ProductWorkspaceIntent {
    data class Read(val action: P2Capability) : ProductWorkspaceIntent
    data class Observe(val action: P2Capability) : ProductWorkspaceIntent
    data class Earlier(val cursor: Long) : ProductWorkspaceIntent
    data class SetReducedMotion(val enabled: Boolean) : ProductWorkspaceIntent
    data object StopObserve : ProductWorkspaceIntent
    data object Synchronize : ProductWorkspaceIntent
    data object Retry : ProductWorkspaceIntent
    data object SignIn : ProductWorkspaceIntent
    data object Configure : ProductWorkspaceIntent
    data object Scan : ProductWorkspaceIntent
    data object Photo : ProductWorkspaceIntent
    data object Recover : ProductWorkspaceIntent
    data object ReturnToBinding : ProductWorkspaceIntent
    data object CloseRecoveryNotice : ProductWorkspaceIntent
}

/** Owns the non-secret UI session. The per-call command sink never becomes a field here. */
internal class ProductWorkspaceViewModel : ViewModel() {
    val routes = WfNavigationState()
    var appearance by mutableStateOf(WfV1Appearance.SYSTEM)
        private set
    private var reducedMotion by mutableStateOf(false)

    fun setMode(value: WfV1Appearance) { appearance = value }
    fun restoreReducedMotion(value: Boolean) { reducedMotion = value }
    fun clearWorkspace() = routes.clear()

    fun present(
        locked: Boolean, refusal: FailureKind?, hasBinding: Boolean, loggedIn: Boolean, signInRequired: Boolean,
        pending: Boolean, welcome: Boolean, guide: Boolean, setup: Boolean, foreground: Boolean,
        proof: ProductAuthorityLease?, pages: Map<P2Capability, P2ReadSnapshot>, gap: ProductReadGap?,
        recovery: ProductRecoveryPresentation, identity: Any?, elapsed: Long, now: Instant,
    ): ProductWorkspaceUiState {
        val verified = proof?.takeIf {
            foreground && loggedIn && !locked && !signInRequired && !pending && refusal == null && it.valid(elapsed)
        }
        val entry = productEntry(hasBinding, loggedIn, pending, verified, elapsed, signInRequired)
        val surface = productBindingSurface(locked, entry, welcome, guide, setup || pending)
        val access = productAccess(locked, refusal, entry, signInRequired, setup)
        val current = verified?.takeIf { access == WfV1Access.AUTHORIZED }
        val available = if (current != null) P2Capability.entries.filter(current.capabilities::has).toSet() else emptySet()
        val visible = when {
            current == null -> emptyMap()
            gap != null -> historicalViews(pages, current, elapsed, now)
            else -> pages.filter { (type, page) ->
                type in available && page.action == type && page.productGrants == current.grants &&
                    page.at >= now.minusSeconds(300) && page.at <= now.plusSeconds(10)
            }
        }
        return ProductWorkspaceUiState(access, surface, available, visible, gap.takeIf { current != null },
            recovery.notice?.project(current, identity, entry, elapsed, foreground && !locked), entry, reducedMotion)
    }

    /** A projection may inspect this foreground session but must never be saved by the ViewModel. */
    fun actions(
        state: ProductWorkspaceUiState, reads: ProductReadSession, now: Instant, elapsed: Long,
    ): ProductActionProjection? {
        val proof = reads.proof.value ?: return null
        if (state.access != WfV1Access.AUTHORIZED || reads.locked.value || !proof.valid(elapsed) ||
            state.available != P2Capability.entries.filter(proof.capabilities::has).toSet() ||
            state.pages.values.any { it.productGrants != proof.grants }) return null
        return ProductActionProjection(state, proof, reads, now)
    }

    fun dispatch(intent: ConnectionIntent, rules: ConnectionRules, active: Boolean, deliver: (ConnectionIntent) -> Unit) {
        if (active && rules.accepts(intent)) deliver(intent)
    }

    fun edit(
        field: ConnectionField, value: String, rules: ConnectionRules, active: Boolean,
        deliver: (ConnectionField, String) -> Unit,
    ) {
        if (active && rules.accepts(field)) deliver(field, value)
    }

    /** Check again at dispatch. The transport checks the live lease before sending and on response. */
    fun dispatch(
        intent: ProductWorkspaceIntent, state: ProductWorkspaceUiState, busy: Boolean,
        deliver: (ProductWorkspaceIntent) -> Unit,
    ) {
        // A remote operation must not block the local accessibility setting.
        if (intent is ProductWorkspaceIntent.SetReducedMotion) {
            if (state.access == WfV1Access.AUTHORIZED && state.reducedMotion == reducedMotion &&
                intent.enabled != reducedMotion) {
                deliver(intent)
                reducedMotion = intent.enabled
            }
            return
        }
        if (busy && intent != ProductWorkspaceIntent.StopObserve &&
            intent != ProductWorkspaceIntent.CloseRecoveryNotice) return
        fun readable(action: P2Capability) = state.access == WfV1Access.AUTHORIZED &&
            action in state.available && action != P2Capability.EVENTS && action != P2Capability.P0_SNAPSHOT
        val enabled = when (intent) {
            is ProductWorkspaceIntent.Read -> readable(intent.action)
            is ProductWorkspaceIntent.Observe -> state.interruption == null && readable(intent.action) &&
                P2Capability.EVENTS in state.available
            is ProductWorkspaceIntent.Earlier -> state.interruption == null &&
                readable(P2Capability.OVERVIEW) && intent.cursor > 0 &&
                state.pages[P2Capability.OVERVIEW]?.details?.nextBefore == intent.cursor
            ProductWorkspaceIntent.Synchronize -> productHomeCatalogs.any(::readable)
            ProductWorkspaceIntent.StopObserve, ProductWorkspaceIntent.CloseRecoveryNotice ->
                state.access == WfV1Access.AUTHORIZED
            ProductWorkspaceIntent.Retry -> state.access != WfV1Access.AUTHORIZED
            else -> state.access != WfV1Access.AUTHORIZED && state.access != WfV1Access.LOCKED
        }
        if (enabled) deliver(intent)
    }
}
