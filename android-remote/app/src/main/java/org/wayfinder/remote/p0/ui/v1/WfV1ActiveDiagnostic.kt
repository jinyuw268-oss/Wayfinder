package org.wayfinder.remote.p0.ui.v1

import android.os.SystemClock
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.LocalLifecycleOwner
import java.time.Instant
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.wayfinder.remote.p0.ActiveDiagnosticUiBinding
import org.wayfinder.remote.p0.ActiveDiagnosticUiController
import org.wayfinder.remote.p0.ActiveDiagnosticUiGrant
import org.wayfinder.remote.p0.ActiveDiagnosticUiPhase
import org.wayfinder.remote.p0.ActiveDiagnosticUiView
import org.wayfinder.remote.p0.R

/** Only reached for a selected route and an explicitly injected diagnostic binding. */
@Composable
internal fun WfV1ActiveDiagnostic(nodeId: String, binding: ActiveDiagnosticUiBinding) {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val controller = remember(binding, nodeId, lifecycle) {
        ActiveDiagnosticUiController(binding, nodeId, SystemClock::elapsedRealtime, Instant::now)
    }
    val scope = rememberCoroutineScope()
    val work = remember(controller) { WfDiagnosticWork() }
    val foreground = rememberDiagnosticForeground(controller) {
        controller.leave()
        work.cancel()
    }
    val epoch = foreground.epoch
    var shown by remember(controller, epoch) { mutableStateOf<ActiveDiagnosticUiGrant?>(null) }
    var view by remember(controller, epoch) { mutableStateOf(ActiveDiagnosticUiView(ActiveDiagnosticUiPhase.HIDDEN)) }

    fun update() {
        if (!foreground.current(epoch)) return
        view = controller.view()
        shown = binding.grant()
        if (view.phase != ActiveDiagnosticUiPhase.WAITING) work.cancel()
    }

    LaunchedEffect(controller, epoch) {
        while (foreground.current(epoch)) {
            update()
            delay(250) // UI expiry/revocation only. Never starts a service request.
        }
    }
    val expected = shown ?: return
    val state = wfActiveDiagnosticSummary(view) ?: return
    val target = binding.nodeAlias?.let { stringResource(R.string.wf_active_diagnostic_node, wfIsolated(it)) }
        ?: stringResource(R.string.wf_active_diagnostic_current_node)
    WfDiagnosticCard(R.string.wf_active_diagnostic_title, R.string.wf_active_diagnostic_start, state, target) { intent ->
        if (foreground.current(epoch) && state.action == intent) {
            when (intent) {
                WfDiagnosticIntent.STOP_WAITING -> controller.cancelWaiting()
                WfDiagnosticIntent.START -> if (expected.sameScope(binding.grant())) {
                    val request = controller.begin()
                    if (request != null) {
                        if (!expected.sameScope(request.grant)) controller.cancelWaiting()
                        else work.start(scope.launch(start = CoroutineStart.LAZY) {
                            try {
                                controller.submit(request)
                            } finally {
                                if (work.finish(coroutineContext[Job])) update()
                            }
                        })
                    }
                }
            }
            update()
        }
    }
}
