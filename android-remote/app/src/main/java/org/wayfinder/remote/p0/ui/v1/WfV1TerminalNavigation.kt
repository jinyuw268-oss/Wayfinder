package org.wayfinder.remote.p0.ui.v1

import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row

internal enum class WfV1TerminalSource { HOME, LIST }

/** Ephemeral selection only. No row, snapshot, authority or request state is retained. */
internal data class WfV1TerminalNavigation(
    val selectedId: String? = null,
    val source: WfV1TerminalSource? = null,
)

internal sealed class WfV1TerminalEvent {
    data class OpenHome(val id: String) : WfV1TerminalEvent()
    data object OpenAll : WfV1TerminalEvent()
    data class OpenList(val id: String) : WfV1TerminalEvent()
    data class SelectPage(val page: WfPage) : WfV1TerminalEvent()
    data object Back : WfV1TerminalEvent()
    data object Reconcile : WfV1TerminalEvent()
}

internal data class WfV1TerminalTransition(
    val page: WfPage,
    val filter: WfV1Filter,
    val navigation: WfV1TerminalNavigation,
)

/** A cached STRICT packet alone is neither current evidence nor a read grant. */
internal fun wfV1TerminalSnapshot(
    snapshot: P2ReadSnapshot?,
    connected: Boolean,
    readOffered: Boolean,
    now: Instant,
): P2ReadSnapshot? = wfV1Current(snapshot, P2Capability.STRICT, connected && readOffered, now)

/** Resolve only through the current, gated STRICT packet; duplicates are invalid. */
internal fun wfV1TerminalRow(snapshot: P2ReadSnapshot?, id: String?): P2Row? {
    val strict = snapshot?.takeIf { it.action == P2Capability.STRICT } ?: return null
    return id?.let { selected -> strict.rows.singleOrNull { it.id == selected } }
}

/** Preserve the home card's risk-first order and its two-row limit. */
internal fun wfV1TerminalHomeRows(snapshot: P2ReadSnapshot?, now: Instant): List<P2Row> {
    val strict = snapshot?.takeIf { it.action == P2Capability.STRICT } ?: return emptyList()
    return strict.rows.sortedBy { wfV1Evidence(it, P2Capability.STRICT, strict.at, now) == WfV1Evidence.VERIFIED }
        .take(2)
}

/** Pure navigation only. currentStrict is always the current, read-gated packet. */
internal fun wfV1TerminalNavigate(
    page: WfPage,
    filter: WfV1Filter,
    navigation: WfV1TerminalNavigation,
    event: WfV1TerminalEvent,
    currentStrict: P2ReadSnapshot?,
): WfV1TerminalTransition {
    val empty = WfV1TerminalNavigation()
    val current = navigation.takeIf {
        page == WfPage.TERMINALS && it.source != null && wfV1TerminalRow(currentStrict, it.selectedId) != null
    } ?: empty
    fun select(id: String, source: WfV1TerminalSource): WfV1TerminalNavigation =
        if (wfV1TerminalRow(currentStrict, id) != null) WfV1TerminalNavigation(id, source) else empty

    return when (event) {
        is WfV1TerminalEvent.OpenHome -> if (page == WfPage.HOME) {
            WfV1TerminalTransition(WfPage.TERMINALS, WfV1Filter.ALL, select(event.id, WfV1TerminalSource.HOME))
        } else WfV1TerminalTransition(page, filter, current)
        WfV1TerminalEvent.OpenAll -> WfV1TerminalTransition(WfPage.TERMINALS, WfV1Filter.ALL, empty)
        is WfV1TerminalEvent.OpenList -> if (page == WfPage.TERMINALS) {
            WfV1TerminalTransition(page, filter, select(event.id, WfV1TerminalSource.LIST))
        } else WfV1TerminalTransition(page, filter, current)
        is WfV1TerminalEvent.SelectPage -> WfV1TerminalTransition(event.page, filter, empty)
        WfV1TerminalEvent.Back -> WfV1TerminalTransition(
            if (current.source == WfV1TerminalSource.LIST) WfPage.TERMINALS else WfPage.HOME,
            filter,
            empty,
        )
        WfV1TerminalEvent.Reconcile -> WfV1TerminalTransition(page, filter, current)
    }
}
