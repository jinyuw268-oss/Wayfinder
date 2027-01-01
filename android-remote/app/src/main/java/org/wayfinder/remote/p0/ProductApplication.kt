package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.LocalWfV1MotionPreference
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfNavigationState
import org.wayfinder.remote.p0.ui.v1.WfNoticeContent
import org.wayfinder.remote.p0.ui.v1.WfNoticeId
import org.wayfinder.remote.p0.ui.v1.WfV1Access
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.WfV1MotionPreference
import org.wayfinder.remote.p0.ui.v1.WfV1Welcome
import org.wayfinder.remote.p0.ui.v1.WfV1Workspace
import org.wayfinder.remote.p0.ui.v1.rememberWfV1MaintenanceFeedback
import org.wayfinder.remote.p0.ui.v1.rememberWfV1WriteFeedback

internal class ProductScreen(
    val connection: ConnectionDisplay, val controls: ConnectionEvents,
    val session: Any, val state: ProductWorkspaceUiState, val appearance: WfV1Appearance,
    val routes: WfNavigationState, val notices: WfNoticeContent, val panel: P0StatusPanel,
    val status: String, val watching: Boolean, val renewing: Boolean, val locked: Boolean,
    val dispatch: (ProductWorkspaceIntent) -> Unit, val choose: (WfV1Appearance) -> Unit,
    val openNotice: (WfNoticeId?) -> Unit, val draftNotice: String?, val dismissNotice: () -> Unit,
    val diagnostic: Pair<P2Row, ActiveDiagnosticUiBinding>?, val recovery: RecoveryDisplay?,
    val recoveryEvents: RecoveryEvents, val phones: Pair<PhoneDisplay, PhoneEvents>?,
    val invitation: InviteApproval?, val strict: Pair<StrictDisplay, StrictEvents>?,
    val maintenance: Pair<MaintenanceDisplay, MaintenanceEvents>?,
    val setup: SetupDisplay? = null,
)

@Composable
internal fun WayfinderScreen(screen: ProductScreen, scan: LiveQrRequest? = null) {
    MaterialTheme {
        Surface(Modifier.fillMaxSize()) {
            key(screen.session) {
                val dispatch = screen.dispatch
                val motion = remember(screen.state.reducedMotion, dispatch) {
                    WfV1MotionPreference(screen.state.reducedMotion) {
                        dispatch(ProductWorkspaceIntent.SetReducedMotion(it))
                    }
                }
                CompositionLocalProvider(LocalWfV1MotionPreference provides motion) {
                    when {
                        screen.connection.rules.showRevokedCleanup(screen.state.access, screen.locked) ->
                            RevokedConnection(screen.connection, screen.controls, screen.appearance, screen.status)
                        scan != null -> LiveQrScanScreen(scan, screen.appearance)
                        else -> screen.Workspace()
                    }
                }
            }
        }
    }
}

@Composable
private fun ProductScreen.Workspace() {
    if (setup != null && !locked && !connection.rules.needsUnbind) {
        TrustedSetupScreen(setup, appearance)
        return
    }
    val guide = state.surface == ProductBindingSurface.GUIDE
    if (state.surface == ProductBindingSurface.WELCOME || guide) {
        WfV1Welcome(scan = { dispatch(ProductWorkspaceIntent.Scan) },
            photo = { dispatch(ProductWorkspaceIntent.Photo) },
            recovery = { dispatch(ProductWorkspaceIntent.Recover) },
            configure = { dispatch(ProductWorkspaceIntent.Configure) },
            startWithHelp = guide, guideNotice = status.takeIf { guide }, appearance = appearance,
            busy = connection.rules.busy, capture = { PairCapture(connection, controls) })
        return
    }
    val busy = connection.rules.busy
    val blocked = state.access != WfV1Access.AUTHORIZED || locked || renewing
    val current = maintenance?.first?.current
    val arm = rememberWfV1MaintenanceFeedback(current?.ref ?: current?.plan?.ref, current?.outcome,
        blocked || current == null || (current.awaiting && !busy))
    val trial = strict?.first
    val armStrict = rememberWfV1WriteFeedback(trial?.operation.orEmpty(), trial?.feedback,
        blocked || trial == null || trial.feedbackBlocked)
    WfV1Workspace(
        access = state.access, overview = panel, message = status, busy = busy, watching = watching,
        interruption = state.interruption, renewalPending = renewing, snapshots = state.pages,
        available = state.available, recoveryNotice = state.recoveryNotice, routes = routes,
        appearanceMode = appearance, chooseAppearance = choose, notices = notices, openNotice = openNotice,
        synchronizeHome = { dispatch(ProductWorkspaceIntent.Synchronize) },
        earlierEvents = { dispatch(ProductWorkspaceIntent.Earlier(it)) },
        draftNotice = {
            draftNotice?.let { WfAction(stringResource(R.string.wf_workspace_dismiss_notice, it),
                primary = false, onClick = dismissNotice) }
        },
        operationNotice = {
            maintenance?.let { (view, events) -> view.TrialNotice(events, arm) }
            strict?.let { (view, events) -> view.TrialNotice(events) }
        },
        objectActions = { row, packet ->
            maintenance?.let { (view, events) -> view.ObjectControls(packet, row, events, arm) }
        },
        phoneActions = { packet ->
            phones?.let { (view, events) ->
                if (view.packet === packet) ProductPhones(view, events, recovery, recoveryEvents)
            }
        },
        readTyped = { action, _ -> dispatch(ProductWorkspaceIntent.Read(action)) },
        observe = { action, _ -> dispatch(ProductWorkspaceIntent.Observe(action)) },
        stopObserve = { dispatch(ProductWorkspaceIntent.StopObserve) },
        retrySignIn = { dispatch(ProductWorkspaceIntent.Retry) },
        signInAgain = if (locked) null else ({ dispatch(ProductWorkspaceIntent.SignIn) }),
        showSetup = state.surface == ProductBindingSurface.FORM,
        returnToBinding = if (state.access == WfV1Access.AUTHORIZED || locked) null
            else ({ dispatch(ProductWorkspaceIntent.ReturnToBinding) }),
        strictDetail = { row, packet -> strict?.let { (view, events) -> view.Detail(row, packet, events) } },
        activeDiagnostic = { row -> diagnostic?.takeIf { it.first === row }?.second },
        sessionOverlay = {
            if (!blocked && state.interruption == null) invitation?.let { ProductInviteReview(it) }
            strict?.let { (view, events) -> view.WriteOverlay(events, armStrict) }
        },
        closeRecoveryNotice = { dispatch(ProductWorkspaceIntent.CloseRecoveryNotice) },
        localPairing = if (locked || connection.rules.needsUnbind) null else ({ PairEntry(connection, controls) }),
        settings = { ConnectionSettings(arm) },
    )
}

@Composable
private fun ProductScreen.ConnectionSettings(arm: () -> Unit) {
    ProductConnectionScreen(connection, controls) {
        recovery?.let {
            HorizontalDivider()
            ProductRecoveryControls(it, recoveryEvents)
        }
        strict?.let { (view, events) -> view.SavedReceipt(events) }
        if (connection.rules.signedIn && maintenance == null) Text(stringResource(R.string.wf_host_maintenance_ungranted))
        maintenance?.let { (view, events) ->
            HorizontalDivider()
            if (view.active) view.PlanEntry(events, arm)
            else Text(view.current.label.ifBlank { stringResource(R.string.wf_host_maintenance_help) })
        }
    }
}
