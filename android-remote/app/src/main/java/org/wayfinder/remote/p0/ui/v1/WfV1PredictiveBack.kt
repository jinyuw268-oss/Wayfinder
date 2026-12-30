package org.wayfinder.remote.p0.ui.v1

import androidx.activity.BackEventCompat
import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

/** Follow only the currently visible destination. Cancellation always restores its resting position. */
internal suspend fun wfV1FollowBack(
    active: () -> Boolean,
    reduced: () -> Boolean,
    show: (Float) -> Unit,
    collect: suspend ((Float, Boolean) -> Unit) -> Unit,
): Boolean {
    var current = active()
    try {
        collect { progress, fromRight ->
            current = current && active()
            val amount = if (current && !reduced() && progress.isFinite()) progress.coerceIn(0f, 1f) else 0f
            show(if (fromRight && amount > 0f) -amount else amount)
        }
        currentCoroutineContext().ensureActive()
        return current && active()
    } finally {
        show(0f)
    }
}

/**
 * The handler reports navigation only, after the system gesture completes.
 * Changing destination or eligibility abandons the previous gesture immediately.
 */
@Composable
internal fun Modifier.wfV1PredictiveBack(
    enabled: Boolean,
    generation: Long,
    onNavigateBack: () -> Unit,
): Modifier {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val offset = remember(enabled, generation, epoch) { mutableFloatStateOf(0f) }
    val currentOffset by rememberUpdatedState(offset)
    val navigate by rememberUpdatedState(onNavigateBack)
    val reduced by rememberUpdatedState(LocalWfV1Motion.current.reduced)
    PredictiveBackHandler(enabled = enabled && epoch != null) { events ->
        val accepted = wfV1FollowBack(
            active = { enabled && foreground.current(epoch) && offset === currentOffset },
            reduced = { reduced },
            show = { offset.floatValue = it },
        ) { frame ->
            events.collect { event -> frame(event.progress, event.swipeEdge == BackEventCompat.EDGE_RIGHT) }
        }
        if (accepted && foreground.current(epoch) && offset === currentOffset) navigate()
    }
    if (!enabled || reduced) return this
    return graphicsLayer { translationX = offset.floatValue * 24.dp.toPx() }
}
