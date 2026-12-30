package org.wayfinder.remote.p0

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.wfV1MaintenanceTitle

@Composable
internal fun ProductStrictControls(scope: ProductObjectScope, preview: (P3Request) -> Unit) {
    val row = scope.row
    if (row.details.kind == "pair") {
        Text(stringResource(R.string.wf_route_local_pair))
        return
    }
    if (row.details.kind !in setOf("node", "chain")) {
        Text(stringResource(R.string.wf_object_local_strict))
        return
    }
    val paused = row.state == "paused"
    val transition = if (paused) P3Kind.STRICT_RESUME else P3Kind.STRICT_PAUSE
    WfContentCard {
        WfSectionTitle(R.string.wf_object_strict_actions)
        for (kind in scope.permitted) {
            val request = scope.request(kind, kind.wire.substringAfter('.'))
            val keepPaused = kind == P3Kind.STRICT_CHECK && paused
            val action = stringResource(if (keepPaused) R.string.wf_object_check_paused else wfV1MaintenanceTitle(kind))
            WfAction(
                stringResource(R.string.wf_object_preview_action, action),
                enabled = !scope.blocked && request != null, primary = false, busy = scope.busy,
                disabledReason = if (request != null) null else stringResource(
                    if (keepPaused) R.string.wf_object_pause_missing else R.string.wf_object_refresh_required,
                ),
            ) { request?.let(preview) }
            if (keepPaused && request != null) Text(stringResource(R.string.wf_object_pause_scope))
        }
        if (transition !in scope.permitted) Text(stringResource(R.string.wf_health_transition_scope))
        if (P3Kind.STRICT_CHECK !in scope.permitted) Text(stringResource(R.string.wf_object_check_unavailable))
    }
}
