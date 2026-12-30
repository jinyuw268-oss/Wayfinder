package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier

internal enum class WfItemChange { STILL, ENTER, WARN }

/** A new item has no prior visual state. A warning replaces success immediately, even during a fade. */
internal fun wfBadgeChange(previous: WfV1Evidence?, next: WfV1Evidence, reduced: Boolean): WfItemChange {
    if (previous == null || next == previous) return WfItemChange.STILL
    return when {
        next == WfV1Evidence.BLOCKED -> WfItemChange.WARN
        next == WfV1Evidence.UNVERIFIED && previous in setOf(WfV1Evidence.VERIFIED,
            WfV1Evidence.PAUSED, WfV1Evidence.GUARD_ONLY, WfV1Evidence.EXIT_UNVERIFIED,
            WfV1Evidence.BLOCKED) -> WfItemChange.WARN
        !reduced && wfV1StatusMark(next) == WfV1StatusMark.CHECK -> WfItemChange.ENTER
        else -> WfItemChange.STILL
    }
}

internal fun wfChoiceChange(previous: Boolean?, selected: Boolean, reduced: Boolean): WfItemChange =
    if (previous == null || previous == selected || reduced) WfItemChange.STILL else WfItemChange.ENTER

/** A reused list position must start fresh even when two objects have the same display name. */
internal class WfItemHistory<T : Any> {
    private var owner: Any? = null
    private var displayed: T? = null

    fun previous(key: Any): T? = displayed.takeIf { key == owner }

    fun commit(key: Any, value: T) {
        owner = key
        displayed = value
    }
}

/** Only a committed presentation counts. An abandoned composition cannot change the baseline.
 * Store a local key and a flag or evidence enum, never a snapshot. No clock or coroutine on first display. */
@Composable
internal fun <T : Any> rememberWfItemChange(
    owner: Any, value: T, decide: (T?, T, Boolean) -> WfItemChange,
): WfItemChange {
    val history = remember { WfItemHistory<T>() }
    val reduced = LocalWfV1Motion.current.reduced
    val change = remember(owner, value, reduced) { decide(history.previous(owner), value, reduced) }
    SideEffect { history.commit(owner, value) }
    return change
}

@Composable
internal fun Modifier.wfItemArrival(change: WfItemChange, generation: Long): Modifier =
    if (change == WfItemChange.ENTER) wfV1Arrival(generation, WfV1Transition.FEEDBACK) else this
