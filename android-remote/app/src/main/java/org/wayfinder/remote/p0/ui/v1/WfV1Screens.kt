package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.launch
import org.wayfinder.remote.p0.ActiveDiagnosticUiBinding
import org.wayfinder.remote.p0.P0ReadPhase
import org.wayfinder.remote.p0.P0StatusPanel
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.ProductReadGap
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.RecoveryAuthorityProjection
import org.wayfinder.remote.p0.productHomeCatalogs
import org.wayfinder.remote.p0.ui.v1.flow.WfAccessRestriction
import org.wayfinder.remote.p0.ui.v1.flow.WfRestrictionIntent
import org.wayfinder.remote.p0.ui.v1.flow.WfV1AccessRestriction

internal enum class WfPage(@get:StringRes val title: Int, val capability: P2Capability?) {
    HOME(R.string.wf_v1_home, P2Capability.OVERVIEW),
    ROUTES(R.string.wf_v1_routes, P2Capability.PROXIES),
    TERMINALS(R.string.wf_v1_terminals, P2Capability.STRICT),
    SUBSCRIPTIONS(R.string.wf_v1_subscriptions, P2Capability.SUBSCRIPTIONS),
    SETTINGS(R.string.wf_v1_settings, null),
}

internal fun wfInitialAuthorizedPage() = WfPage.HOME

/** Single authorized result location. Both the initial home and an already-open settings page use it. */
internal fun wfRecoveryNoticeForPage(page: WfPage, notice: RecoveryAuthorityProjection?) =
    notice?.takeIf { page == WfPage.HOME || page == WfPage.SETTINGS }

@Composable
internal fun WfV1Welcome(
    scan: () -> Unit, photo: () -> Unit, recovery: () -> Unit, configure: () -> Unit, startWithHelp: Boolean = false,
    guideNotice: String? = null, appearance: WfV1Appearance = WfV1Appearance.SYSTEM,
    busy: Boolean = false, capture: @Composable () -> Unit = {},
) {
    var help by rememberSaveable(startWithHelp) { mutableStateOf(startWithHelp) }
    var recovering by remember { mutableStateOf(false) }
    WfV1Theme(appearance) {
        WfFullColumn {
            WfHero(R.string.wf_v1_brand, R.string.wf_v1_manage, compass = true)
            WfContentCard {
                WfSectionTitle(R.string.wf_v1_welcome)
                Text(stringResource(R.string.wf_v1_welcome_explain))
                WfAction(R.string.wf_v1_scan, busy = busy, onClick = scan)
                WfAction(R.string.wf_setup_photo, primary = false, busy = busy, onClick = photo)
                Text(stringResource(R.string.wf_setup_photo_notice))
            }
            WfButton(R.string.wf_v1_recovery, { recovering = true }, primary = false, enabled = !busy)
            WfButton(if (help) R.string.wf_v1_close_help else R.string.wf_v1_help, { help = !help }, primary = false)
            guideNotice?.let { Text(it) }
            if (help) WfContentCard {
                Text(stringResource(R.string.wf_v1_help_info))
                WfButton(R.string.wf_v1_manual, configure, primary = false, enabled = !busy)
            }
        }
        if (recovering) WfReviewSheet(
            title = R.string.wf_v1_recovery, close = { recovering = false },
            actions = {
                WfAction(R.string.wf_setup_scan_recovery, busy = busy) { recovering = false; scan() }
                WfAction(R.string.wf_workspace_cancel, primary = false) { recovering = false }
            },
        ) {
            Text(stringResource(R.string.wf_setup_recover_help))
            WfAction(R.string.wf_setup_recover_other, primary = false, busy = busy) {
                recovering = false
                recovery()
            }
        }
        capture()
    }
}

/**
 * Components render current product evidence and emit intents. They neither
 * authorize operations nor consult credentials or the network.
 */
@Composable
internal fun WfV1Workspace(
    access: WfV1Access,
    overview: P0StatusPanel,
    message: String,
    busy: Boolean,
    snapshots: Map<P2Capability, P2ReadSnapshot>,
    readTyped: (P2Capability, String) -> Unit,
    watching: Boolean,
    observe: (P2Capability, String) -> Unit,
    stopObserve: () -> Unit,
    retrySignIn: () -> Unit,
    showSetup: Boolean = false,
    returnToBinding: (() -> Unit)? = null,
    available: Set<P2Capability> = emptySet(),
    strictDetail: (@Composable (P2Row, P2ReadSnapshot) -> Unit)? = null,
    sessionOverlay: (@Composable () -> Unit)? = null,
    activeDiagnostic: ((P2Row) -> ActiveDiagnosticUiBinding?)? = null,
    recoveryNotice: RecoveryAuthorityProjection? = null,
    closeRecoveryNotice: () -> Unit = {},
    synchronizeHome: (() -> Unit)? = null,
    earlierEvents: ((Long) -> Unit)? = null,
    objectActions: (@Composable (P2Row, P2ReadSnapshot) -> Unit)? = null,
    phoneActions: (@Composable (P2ReadSnapshot) -> Unit)? = null,
    operationNotice: (@Composable () -> Unit)? = null,
    draftNotice: (@Composable () -> Unit)? = null,
    signInAgain: (() -> Unit)? = null,
    renewalPending: Boolean = false,
    interruption: ProductReadGap? = null,
    routes: WfNavigationState? = null,
    appearanceMode: WfV1Appearance? = null,
    chooseAppearance: ((WfV1Appearance) -> Unit)? = null,
    notices: WfNoticeContent = WfNoticeContent(),
    openNotice: (WfNoticeId?) -> Unit = {},
    localPairing: (@Composable () -> Unit)? = null,
    settings: @Composable () -> Unit,
) {
    var localMode by remember { mutableStateOf(WfV1Appearance.SYSTEM) }
    val appearance = appearanceMode ?: localMode
    val setAppearance = chooseAppearance ?: { choice: WfV1Appearance -> localMode = choice }
    WfV1Theme(appearance) {
        WfV1ReviewBoundary(allowed = access == WfV1Access.AUTHORIZED && !renewalPending && interruption == null)
        if (access != WfV1Access.AUTHORIZED) {
            // Moving out of AUTHORIZED removes all page, filter and detail state.
            // In particular no stale authorized object can be recovered by navigating back.
            WfAccessOnly(access, message, busy, retrySignIn, showSetup, returnToBinding, signInAgain, localPairing, settings)
        } else {
            WfAuthorized(overview, message, busy, snapshots, readTyped, watching, observe, stopObserve,
                appearance, setAppearance, available, strictDetail, activeDiagnostic, recoveryNotice, closeRecoveryNotice,
                synchronizeHome, earlierEvents, objectActions, phoneActions, operationNotice, draftNotice,
                interruption ?: ProductReadGap.RECHECKING.takeIf { renewalPending },
                routes ?: remember { WfNavigationState() }, notices, openNotice, settings)
            sessionOverlay?.invoke()
        }
    }
}

@Composable
private fun WfAccessOnly(
    access: WfV1Access,
    message: String,
    busy: Boolean,
    retrySignIn: () -> Unit,
    showSetup: Boolean,
    returnToBinding: (() -> Unit)?,
    signInAgain: (() -> Unit)?,
    localPairing: (@Composable () -> Unit)?,
    setup: @Composable () -> Unit,
) {
    val (title, explanation) = when (access) {
        WfV1Access.PENDING_APPROVAL -> R.string.wf_v1_waiting to R.string.wf_v1_waiting_explain
        WfV1Access.NEEDS_SIGN_IN -> R.string.wf_v1_sign_in to R.string.wf_v1_signin_explain
        WfV1Access.NEEDS_DEVICE_CHECK -> R.string.wf_v1_device_check to R.string.wf_v1_device_check_explain
        WfV1Access.LOCKED -> R.string.wf_v1_locked to R.string.wf_v1_locked_explain
        WfV1Access.FROZEN -> R.string.wf_v1_frozen to R.string.wf_v1_revoked_explain
        WfV1Access.REVOKED -> R.string.wf_v1_revoked to R.string.wf_v1_revoked_explain
        else -> R.string.wf_v1_unbound to R.string.wf_v1_unbound_explain
    }
    val restriction = when (access) {
        WfV1Access.FROZEN -> WfAccessRestriction.FROZEN
        WfV1Access.REVOKED -> WfAccessRestriction.REVOKED
        WfV1Access.SESSION_EXPIRED -> WfAccessRestriction.SESSION_EXPIRED
        else -> null
    }
    WfFullColumn {
        WfHero(R.string.wf_v1_brand, R.string.wf_v1_manage, compass = true)
        if (busy && access == WfV1Access.NEEDS_DEVICE_CHECK) {
            WfContentCard {
                WfSectionTitle(R.string.wf_v1_connecting)
                Text(stringResource(R.string.wf_v1_device_check_explain))
                WfV1WaitNotice(true, title.toLong(), stringResource(R.string.wf_v1_connecting))
            }
            return@WfFullColumn
        }
        if (restriction != null) {
            WfV1AccessRestriction(restriction, busy) { intent ->
                when (intent) {
                    WfRestrictionIntent.OPEN_BROWSER -> signInAgain?.invoke()
                    WfRestrictionIntent.RETURN_TO_PAIRING -> returnToBinding?.invoke()
                    WfRestrictionIntent.RECHECK, WfRestrictionIntent.UNLOCK -> retrySignIn()
                }
            }
            if (access == WfV1Access.SESSION_EXPIRED) {
                if (message.isNotBlank()) Text(message, color = LocalWfV1Palette.current.muted)
                returnToBinding?.let { WfButton(R.string.wf_v1_start_over, it, primary = false, enabled = !busy) }
            }
            if (access == WfV1Access.FROZEN || access == WfV1Access.SESSION_EXPIRED) localPairing?.invoke()
            return@WfFullColumn
        }
        WfContentCard {
            WfSectionTitle(title)
            Text(stringResource(explanation))
            if (message.isNotBlank() && access !in setOf(WfV1Access.FROZEN, WfV1Access.REVOKED)) {
                Text(message, color = LocalWfV1Palette.current.muted)
            }
        }
        if (showSetup && access in setOf(WfV1Access.UNBOUND, WfV1Access.NEEDS_SIGN_IN, WfV1Access.PENDING_APPROVAL)) {
            setup()
        } else if (access in setOf(WfV1Access.NEEDS_SIGN_IN, WfV1Access.NEEDS_DEVICE_CHECK, WfV1Access.LOCKED,
                WfV1Access.PENDING_APPROVAL)) {
            val action = when (access) {
                WfV1Access.LOCKED -> R.string.wf_v1_unlock
                WfV1Access.NEEDS_DEVICE_CHECK -> R.string.wf_v1_retry_device_check
                WfV1Access.PENDING_APPROVAL -> R.string.wf_v1_check_approval
                else -> R.string.wf_v1_browser
            }
            WfButton(action, retrySignIn, enabled = !busy)
        }
        if (access == WfV1Access.NEEDS_DEVICE_CHECK) signInAgain?.let {
            WfButton(R.string.wf_v1_sign_in_again, it, primary = false, enabled = !busy)
        }
        if (!showSetup && access in setOf(WfV1Access.NEEDS_SIGN_IN, WfV1Access.NEEDS_DEVICE_CHECK))
            localPairing?.invoke()
        returnToBinding?.takeIf { access != WfV1Access.FROZEN }?.let {
            WfButton(R.string.wf_v1_start_over, it, primary = false, enabled = !busy)
        }
    }
}

@Composable
private fun WfAuthorized(
    overview: P0StatusPanel,
    message: String,
    busy: Boolean,
    snapshots: Map<P2Capability, P2ReadSnapshot>,
    readTyped: (P2Capability, String) -> Unit,
    watching: Boolean,
    observe: (P2Capability, String) -> Unit,
    stopObserve: () -> Unit,
    appearance: WfV1Appearance,
    setAppearance: (WfV1Appearance) -> Unit,
    available: Set<P2Capability>,
    strictDetail: (@Composable (P2Row, P2ReadSnapshot) -> Unit)?,
    activeDiagnostic: ((P2Row) -> ActiveDiagnosticUiBinding?)?,
    recoveryNotice: RecoveryAuthorityProjection?,
    closeRecoveryNotice: () -> Unit,
    synchronizeHome: (() -> Unit)?,
    earlierEvents: ((Long) -> Unit)?,
    objectActions: (@Composable (P2Row, P2ReadSnapshot) -> Unit)?,
    phoneActions: (@Composable (P2ReadSnapshot) -> Unit)?,
    operationNotice: (@Composable () -> Unit)?,
    draftNotice: (@Composable () -> Unit)?,
    interruption: ProductReadGap?,
    routes: WfNavigationState,
    notices: WfNoticeContent,
    openNotice: (WfNoticeId?) -> Unit,
    settings: @Composable () -> Unit,
) {
    val p = LocalWfV1Palette.current
    val window = rememberWfV1Window()
    val positions = remember(routes) { WfWorkspacePositions() }
    val titleFocus = remember { FocusRequester() }
    val scope = rememberCoroutineScope()
    val departure = rememberCredentialDeparture()
    val selectedFeedback = rememberWfV1SelectionFeedback()
    val font = LocalDensity.current.fontScale
    val now = wfEvidenceTime(snapshots)
    val disconnected = overview.connection in setOf(P0ReadPhase.INTERRUPTED, P0ReadPhase.READ_AGAIN,
        P0ReadPhase.RECHECK, P0ReadPhase.NO_SESSION, P0ReadPhase.CONFIG_CHANGED)
    val live = !disconnected && interruption == null
    val offline = disconnected || interruption == ProductReadGap.DISCONNECTED
    val catalog = WfWorkspaceCatalog(snapshots, available, !disconnected, live, now)
    val stored = routes.current
    val nav = stored.reconcile(catalog)
    val page = nav.page
    val destination = nav.destination
    val current = catalog.page(page)
    val row = catalog.find(page, destination.objectId)
    val rows = catalog.visible(page, nav.current)
    val summary = catalog.overview
    val phoneList = rememberWfPhoneListRead(nav.generation, destination.panel == WfPanel.PHONES,
        !disconnected && P2Capability.OVERVIEW in available && summary?.productGrants?.snapshotDetails != false,
        busy || watching) { readTyped(P2Capability.OVERVIEW, "catalog") }
    val health = catalog.health
    val latest = wfV1LastSync(snapshots.values, now)
    val healthState = wfHealthUiState(overview.connection, interruption, summary, health, catalog.strict, latest, now)
    val pageOffered = page.capability?.let(available::contains) == true
    val healthOffered = P2Capability.HEALTH in available
    val single = if (page == WfPage.SUBSCRIPTIONS && destination.root)
        wfV1SingleSubscription(current, pageOffered && !disconnected, now) else null
    val catalogPage = page == WfPage.TERMINALS || page == WfPage.ROUTES || page == WfPage.SUBSCRIPTIONS
    val showList = catalogPage && destination.root && single == null
    val section = positions.section(destination)

    // Remove invalid selections in this frame. A pending discard must not reopen one later.
    LaunchedEffect(stored, nav) {
        if (stored !== nav) {
            if (stored.destination != nav.destination) departure.cancel()
            routes.change(stored, nav)
        }
    }
    LaunchedEffect(recoveryNotice, destination) {
        if (page == WfPage.SETTINGS && destination.root && recoveryNotice != null) section.scrollTo(0)
    }
    LaunchedEffect(nav.generation) {
        when {
            nav.transition == WfV1Transition.PUSH && !destination.root -> section.scrollTo(0)
            showList && nav.returnFocus != null -> {
                val list = positions.list(page)
                val index = rows.indexOfFirst { it.id == nav.returnFocus }
                // Header is item zero. Keep the exact offset when the same row remains visible.
                if (index < 0) list.scrollToItem(0)
                else if (list.layoutInfo.visibleItemsInfo.none { it.key == nav.returnFocus }) list.scrollToItem(index + 1)
            }
            stored.destination != destination -> {
                if (showList) positions.list(page).scrollToItem(0) else section.scrollTo(0)
            }
        }
    }

    fun change(next: WfWorkspaceNavigation, selection: Boolean = false) {
        if (next == nav) return
        departure.request {
            if (routes.change(nav, next)) {
                if (watching && next.page != page) stopObserve()
                if (selection) selectedFeedback(true)
            }
        }
    }
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val tabs = remember(routes, nav, epoch) { routes.TabFrame(nav) }
    fun select(next: WfPage) {
        if (!foreground.current(epoch) || departure.ticket != null || !tabs.offer(next)) return
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            withFrameNanos {
                val target = tabs.take() ?: return@withFrameNanos
                if (!foreground.current(epoch) || departure.ticket != null) return@withFrameNanos
                if (page == target) {
                    scope.launch {
                        if (showList) positions.list(page).scrollToItem(0) else section.scrollTo(0)
                    }
                } else change(nav.tab(target), selection = true)
            }
        }
    }
    fun go(panel: WfPanel) = change(nav.push(WfDestination(page, panel)))
    fun back() = change(nav.backToSource(catalog))
    fun openObject(next: WfPage, id: String) {
        if (catalog.find(next, id) != null)
            change(nav.push(WfDestination(next, WfPanel.OBJECT, objectId = id)), selection = true)
    }
    fun chooseTarget(id: String) {
        if (wfRouteTarget(catalog.strict, id, now, live)?.id == id)
            change(nav.chooseTarget(id), selection = true)
    }
    fun updateOptions(next: WfWorkspaceNavigation) {
        if (!routes.change(nav, next)) return
        if (nav.current.filter != next.current.filter) selectedFeedback(true)
        if (nav.current.filter != next.current.filter || nav.current.query != next.current.query)
            scope.launch { positions.list(page).scrollToItem(0) }
    }
    val history: @Composable () -> Unit = {
        WfOperationHistory(summary, busy || watching, earlierEvents,
            compact = destination.panel != WfPanel.HISTORY,
            expanded = destination.panel in nav.current.expanded,
            onExpandedChange = { updateOptions(nav.history(it)) },
            onOpenRecord = { revision ->
                if (catalog.record(revision))
                    change(nav.push(WfDestination(page, WfPanel.RECORD, revision = revision)))
            })
    }
    val readActions: @Composable () -> Unit = {
        WfReadButtons(page, busy, !live, message, { readTyped(it, "catalog") },
            watching, { observe(it, "catalog") }, stopObserve, available,
            synchronizeHome.takeIf { page == WfPage.HOME })
    }
    val title = when (destination.panel) {
        WfPanel.DIAGNOSIS -> R.string.wf_v1_diagnose
        WfPanel.PHONES -> R.string.wf_settings_phones
        WfPanel.HISTORY -> R.string.wf_settings_history
        WfPanel.RECORD -> R.string.wf_settings_record
        WfPanel.ABOUT -> R.string.wf_settings_about
        else -> if (page == WfPage.HOME) R.string.wf_v1_brand else page.title
    }
    val body: @Composable () -> Unit = {
        when (destination.panel) {
            WfPanel.DIAGNOSIS -> {
                WfHealthDiagnostics(healthState, summary, health, now, healthOffered)
                WfAction(R.string.wf_v1_diagnostics_refresh_status, busy = busy,
                    enabled = if (synchronizeHome != null) productHomeCatalogs.any { it in available } else healthOffered) {
                    if (synchronizeHome != null) synchronizeHome() else readTyped(P2Capability.HEALTH, "catalog")
                }
                if (summary != null) WfContentCard { history() }
                val offered = P2Capability.POLICY in available
                val policy = wfV1PolicySnapshot(snapshots[P2Capability.POLICY], live, offered, now)
                WfPolicySummary(policy, offered, !busy && live) { readTyped(P2Capability.POLICY, "catalog") }
            }
            WfPanel.PHONES -> WfAccountSection(summary.takeIf { live }, phoneList, phoneActions)
            WfPanel.HISTORY -> WfContentCard { history() }
            WfPanel.RECORD -> destination.revision?.let { WfOperationRecord(summary, it, ::back) }
            WfPanel.ABOUT -> WfContentCard { WfAbout(available, summary, !live, notices, openNotice) }
            WfPanel.OBJECT -> if (row != null && current != null)
                WfObjectDetail(row, current, catalog, departure, objectActions, strictDetail, activeDiagnostic)
            WfPanel.ROOT -> when (page) {
                WfPage.HOME -> {
                    WfHome(healthState, health, summary, catalog.strict, P2Capability.STRICT in available, now, !live,
                        navigateTerminals = { shortcut ->
                            change(nav.push(WfDestination(WfPage.TERMINALS, shortcut = shortcut)))
                        },
                        terminalRow = { item, packet ->
                            WfCatalogEntry(nav, positions, item, packet, now, live, null) {
                                openObject(WfPage.TERMINALS, item.id)
                            }
                        },
                        showDiagnostics = { go(WfPanel.DIAGNOSIS) }, openPage = {
                            change(nav.push(WfDestination(it, shortcut = WfHomeShortcut.SUBSCRIPTIONS)))
                        },
                        available = available, busy = busy || watching, history = history)
                    readActions()
                }
                WfPage.SETTINGS -> WfSettingsSection(summary, { go(WfPanel.PHONES) }, { go(WfPanel.HISTORY) },
                    { go(WfPanel.DIAGNOSIS) }, { go(WfPanel.ABOUT) }, appearance = {
                        WfAppearance(appearance) { choice ->
                            if (choice != appearance) {
                                setAppearance(choice)
                                selectedFeedback(true)
                            }
                        }
                    }, session = settings)
                WfPage.SUBSCRIPTIONS -> if (single != null && current != null) {
                    WfObjectDetail(single, current, catalog, departure, objectActions, strictDetail, activeDiagnostic)
                    readActions()
                }
                else -> Unit
            }
        }
    }

    BoxWithConstraints(Modifier.fillMaxSize().background(p.background).wfV1SafeDrawing(window)) {
        val layout = window.layout(maxWidth.value, maxHeight.value, font)
        val gutter = layout.gutterDp.dp
        val split = row != null && layout.splitDetail
        val header: @Composable () -> Unit = {
            Box(Modifier.wfV1HeaderBounds(window)) {
                WfHeader(title, page == WfPage.HOME && destination.root,
                    if (!destination.root || nav.sources.isNotEmpty()) ::back else null, layout, titleFocus)
                // An inline list header can be offscreen. Request focus only while it is actually mounted.
                if (nav.generation > 0) {
                    LaunchedEffect(nav.generation) {
                        withFrameNanos { }
                        // Give the actual origin the first request. The lazy row may mount after scrolling.
                        if (nav.returnTo != null) {
                            if (showList && rows.any { it.id == nav.returnFocus }) return@LaunchedEffect
                            withFrameNanos { }
                        }
                        positions.requestOnce(nav.generation, titleFocus)
                    }
                }
            }
        }
        val notice: @Composable () -> Unit = {
            Column(Modifier.wfV1NoticeBounds(window)) {
                if (!live) WfNotice(latest, gutter, offline)
                if (!disconnected) draftNotice?.invoke()
            }
        }
        val prefix: @Composable () -> Unit = {
            if (layout.inlineHeader) header()
            if (layout.inlineOfflineNotice) notice()
            if (destination.root) wfRecoveryNoticeForPage(page, recoveryNotice)?.let {
                WfRecoveryAuthorityNotice(it, closeRecoveryNotice)
            }
        }
        Row(Modifier.fillMaxSize()) {
            if (layout.rail) WfNavigation(page, { next -> select(next) }, layout)
            Column(Modifier.weight(1f).fillMaxHeight()) {
                if (!layout.inlineHeader) header()
                // A pending operation must remain reachable after scrolling or enlarging text.
                // The banner may itself scroll if two original receipts need attention.
                Column(
                    Modifier.fillMaxWidth().wfTransactionBounds(window).heightIn(max = layout.transactionMaxHeightDp.dp)
                        .verticalScroll(rememberScrollState()).padding(horizontal = gutter),
                ) {
                    if (!disconnected) operationNotice?.invoke()
                }
                if (!layout.inlineOfflineNotice) notice()
                val content = Modifier.weight(1f).fillMaxWidth()
                    .wfV1Arrival(nav.generation, nav.transition)
                    .wfV1PredictiveBack(nav.canBack, nav.generation) { back() }
                val restore = remember(nav.generation, positions) {
                    nav.returnTo?.let { WfWorkspaceReturn(it, nav.generation, positions) }
                }
                CompositionLocalProvider(LocalWorkspaceReturn provides restore) {
                    Box(content, contentAlignment = Alignment.TopCenter) {
                        val width = if (split) layout.splitMaxWidthDp.dp else WfV1Size.maxColumn
                        val viewport = Modifier.widthIn(max = width).fillMaxSize()
                            .padding(start = gutter, end = gutter, top = WfV1Space.actionGap, bottom = WfV1Space.rowGap)
                        val list: @Composable (Modifier) -> Unit = { modifier ->
                            WfCatalogPane(nav, catalog, rows, positions, if (split) row?.id else null,
                                disconnected, pageOffered, font >= 1.3f, modifier, prefix, readActions, strictDetail,
                                ::updateOptions, ::chooseTarget, { openObject(page, it.id) })
                        }
                        if (split) {
                            Row(viewport, horizontalArrangement = Arrangement.spacedBy(WfV1Space.sectionGap)) {
                                list(Modifier.width(layout.listWidthDp.dp))
                                Column(Modifier.weight(1f).fillMaxHeight().verticalScroll(section),
                                    verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) { body() }
                            }
                        } else if (showList) {
                            list(viewport)
                        } else {
                            Column(viewport.verticalScroll(section),
                                verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
                                prefix()
                                body()
                            }
                        }
                    }
                }
                if (!layout.rail) Box(Modifier.wfV1BottomBounds(window, layout)) {
                    WfNavigation(page, { next -> select(next) }, layout)
                }
            }
        }
    }
}
