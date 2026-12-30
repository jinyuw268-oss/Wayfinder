package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row

internal enum class WfPanel { ROOT, OBJECT, DIAGNOSIS, PHONES, HISTORY, RECORD, ABOUT }

internal fun wfHistoryCollapsedSize(compact: Boolean) = if (compact) 3 else 8

internal enum class WfHomeShortcut { TERMINALS, CHECK_EXIT, SUBSCRIPTIONS }

internal data class WfDestination(
    val page: WfPage = wfInitialAuthorizedPage(),
    val panel: WfPanel = WfPanel.ROOT,
    val objectId: String? = null,
    val revision: Long? = null,
    val shortcut: WfHomeShortcut? = null,
) {
    val root get() = panel == WfPanel.ROOT
}

internal data class WfPageOptions(
    val query: String = "",
    val filter: WfV1Filter = WfV1Filter.ALL,
    val expanded: Set<WfPanel> = emptySet(),
)

/** Selections contain references only. No request, receipt, snapshot, or host is retained. */
internal data class WfWorkspaceNavigation(
    val destination: WfDestination = WfDestination(),
    val sources: List<WfDestination> = emptyList(),
    val options: Map<WfPage, WfPageOptions> = emptyMap(),
    val targetId: String? = null,
    val generation: Long = 0L,
    val transition: WfV1Transition = WfV1Transition.IMMEDIATE,
    val returnTo: WfDestination? = null,
) {
    val returnFocus get() = returnTo?.objectId
    val page get() = destination.page
    val current get() = options[page] ?: WfPageOptions()
    val canBack get() = !destination.root || page != WfPage.HOME || sources.isNotEmpty()

    private fun update(value: WfPageOptions) = copy(options = options + (page to value))
    fun search(value: String) = update(current.copy(query = value.take(48)))
    fun filter(value: WfV1Filter) = update(current.copy(filter = value))
    fun resetList() = update(current.copy(query = "", filter = WfV1Filter.ALL))
    fun history(open: Boolean): WfWorkspaceNavigation {
        val key = destination.panel
        return update(current.copy(expanded = if (open) current.expanded + key else current.expanded - key))
    }

    private fun move(
        target: WfDestination, path: List<WfDestination>, motion: WfV1Transition, focus: WfDestination? = null,
    ) = copy(destination = target, sources = path, generation = generation + 1, transition = motion, returnTo = focus)

    fun tab(next: WfPage) = if (page == next) this else move(WfDestination(next), emptyList(), WfV1Transition.TAB)

    fun push(target: WfDestination): WfWorkspaceNavigation {
        if (target == destination) return this
        // A comparison in the right pane replaces only that pane, not the route back to the list.
        val path = if (target.panel == WfPanel.OBJECT && destination.panel == WfPanel.OBJECT) sources
            else sources + destination
        return move(target, path, WfV1Transition.PUSH)
    }

    fun back(invalidated: Boolean = false): WfWorkspaceNavigation {
        if (!canBack) return this
        val next = sources.lastOrNull() ?: WfDestination()
        return move(next, sources.dropLast(1), if (invalidated) WfV1Transition.IMMEDIATE else WfV1Transition.POP,
            destination.takeIf { !invalidated && sources.isNotEmpty() })
    }

    // A newer event may have moved the originating row off the first page.
    // Reveal it in the same navigation step, before the heading can take focus.
    fun backToSource(catalog: WfWorkspaceCatalog): WfWorkspaceNavigation {
        val previous = back()
        if (destination.panel != WfPanel.RECORD || previous.returnTo == null) return previous
        val index = wfOperationEvents(catalog.overview)?.indexOfFirst { it.revision == destination.revision }
            ?: return previous
        val compact = previous.destination.panel != WfPanel.HISTORY
        return if (index >= wfHistoryCollapsedSize(compact)) previous.history(true) else previous
    }

    fun chooseTarget(id: String) = if (id == targetId) this else
        copy(targetId = id, generation = generation + 1, transition = WfV1Transition.IMMEDIATE, returnTo = null)

    /** Reconcile before drawing. A removed item never resolves to a different object at the same index. */
    fun reconcile(catalog: WfWorkspaceCatalog): WfWorkspaceNavigation {
        val valid = when (destination.panel) {
            WfPanel.OBJECT -> catalog.find(page, destination.objectId) != null
            WfPanel.RECORD -> catalog.record(destination.revision)
            else -> true
        }
        if (!valid) return back(invalidated = true)
        // Bind even an automatic single choice. A later refresh must not silently select a different device.
        if (page == WfPage.ROUTES && targetId == null) {
            val sole = wfRouteTarget(catalog.strict, null, catalog.now, catalog.live)
            if (sole != null) return copy(targetId = sole.id)
        }
        return this
    }
}

/** Ephemeral, rebuilt from currently readable pages after every change of authority or clock. */
internal class WfWorkspaceCatalog(
    snapshots: Map<P2Capability, P2ReadSnapshot>,
    private val available: Set<P2Capability>, private val connected: Boolean,
    val live: Boolean, val now: Instant,
) {
    private fun readable(kind: P2Capability) = connected && kind in available
    val strict = wfV1TerminalSnapshot(snapshots[P2Capability.STRICT], connected,
        P2Capability.STRICT in available, now)
    val routes = wfV1RouteSnapshot(snapshots[P2Capability.PROXIES], connected,
        P2Capability.PROXIES in available, now)
    val feeds = wfV1Current(snapshots[P2Capability.SUBSCRIPTIONS], P2Capability.SUBSCRIPTIONS,
        readable(P2Capability.SUBSCRIPTIONS), now)
    val overview = wfV1Current(snapshots[P2Capability.OVERVIEW], P2Capability.OVERVIEW,
        live && readable(P2Capability.OVERVIEW), now)
    val health = wfV1HealthSnapshot(snapshots[P2Capability.HEALTH], live && connected,
        P2Capability.HEALTH in available, now)

    fun page(page: WfPage): P2ReadSnapshot? = when (page) {
        WfPage.TERMINALS -> strict
        WfPage.ROUTES -> routes
        WfPage.SUBSCRIPTIONS -> feeds
        WfPage.HOME -> overview
        WfPage.SETTINGS -> null
    }
    fun find(page: WfPage, id: String?): P2Row? = when {
        id == null -> null
        page == WfPage.TERMINALS -> wfV1TerminalRow(strict, id)
        else -> this.page(page)?.rows?.singleOrNull { it.id == id }
    }
    fun record(revision: Long?) = revision != null &&
        wfRecordByRevision(overview, revision) != null

    fun visible(page: WfPage, options: WfPageOptions): List<P2Row> {
        val packet = this.page(page) ?: return emptyList()
        val rows = if (page == WfPage.TERMINALS)
            wfV1Filtered(packet.rows, packet.at, options.filter, now, live) else packet.rows
        val query = options.query.trim()
        return if (query.isEmpty()) rows else rows.filter { wfAliasMatches(it.alias, query) }
    }
}

/** Even a delayed discard confirmation cannot change a newer screen or authority. */
internal class WfNavigationState {
    var current by mutableStateOf(WfWorkspaceNavigation())
        private set

    /** Only primary tabs may replace a pending choice before the next frame. */
    inner class TabFrame(private val origin: WfWorkspaceNavigation) {
        private var pending: WfPage? = null

        /** True only for the first click, which schedules the drain. */
        fun offer(page: WfPage): Boolean {
            if (current !== origin) return false
            val first = pending == null
            pending = page
            return first
        }

        fun take(): WfPage? {
            val page = pending
            pending = null
            return page.takeIf { current === origin }
        }
    }

    fun change(previous: WfWorkspaceNavigation, next: WfWorkspaceNavigation): Boolean {
        if (current !== previous || previous == next) return false
        current = next
        return true
    }

    fun clear() {
        current = WfWorkspaceNavigation(generation = current.generation + 1)
    }
}
