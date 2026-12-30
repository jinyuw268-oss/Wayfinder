package org.wayfinder.remote.p0

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.wayfinder.remote.p0.ui.v1.wfReviewNeedsPage

internal enum class PlanArrival { WAIT, OPEN, CLEAR }

/** Only the object which requested this preview can present it immediately. A settings visit,
 * restored page, failed read or an existing receipt cannot recreate that intent. */
internal fun P3ConnectedState.planArrival(
    expected: P3Kind?, same: Boolean, waiting: Boolean, visible: Boolean,
): PlanArrival = when {
    expected == null || !same || !visible || ref != null || awaiting -> PlanArrival.CLEAR
    plan != null -> if (plan.kind == expected) PlanArrival.OPEN else PlanArrival.CLEAR
    waiting -> PlanArrival.WAIT
    else -> PlanArrival.CLEAR
}

internal fun P3ConnectedState.previewReference(): P3Reference? =
    if (ref == null && !awaiting) plan?.ref else null

/** UI lifetime only. Opening and closing never call a business command. */
internal class MaintenancePanel(show: Boolean) {
    var opening by mutableStateOf(if (show) Any() else null)
        private set
    private var retired = false

    fun open(waiting: Boolean) {
        if (!retired && !waiting && opening == null) opening = Any()
    }

    fun close(ticket: Any) {
        if (ticket === opening) opening = null
    }

    fun retire() { retired = true }

    /** A callback from a previous opening must not operate a reopened sheet. */
    fun current(ticket: Any) = !retired && ticket === opening
}

/** One rendered set of buttons can dispatch only once. The owner still validates the original
 * plan and reference, freshness, grant and health. A new system check requires a fresh click. */
internal class MaintenancePanelActions(private val panel: MaintenancePanel, private val ticket: Any) {
    private var available = true

    fun retire() { available = false }

    fun send(waiting: Boolean, action: () -> Unit) {
        if (!available || waiting || !panel.current(ticket)) return
        available = false
        action()
    }
}

/** Use authorized display names only. An opaque credential or raw member ID is not a label. */
internal fun MaintenanceReview.fullReviewPage(name: (String) -> String?): Boolean {
    if (isFeed || inPlaceChain || (plan?.rows?.size ?: 0) > 1) return true
    val values = buildList {
        add(state.label)
        plan?.let { plan ->
            addAll(maintenancePlanLabels(plan.rows, plan.kind, name).map { it.second })
        }
        paused?.let { add(it.alias); addAll(it.hops) }
        checked?.let { add(it.alias) }
    }
    return wfReviewNeedsPage(1, *values.toTypedArray())
}
