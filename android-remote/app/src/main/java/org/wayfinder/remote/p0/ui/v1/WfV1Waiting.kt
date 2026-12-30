package org.wayfinder.remote.p0.ui.v1

import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.R

internal enum class WfV1WaitStage { IDLE, LOCKED, BUSY, EXPLAIN }

internal const val WF_BUSY_MS = 200L
internal const val WF_EXPLAIN_MS = 2_000L
internal const val WF_MIN_FEEDBACK_MS = 3_000L
internal const val WF_FEEDBACK_EXIT_MS = 120

internal fun wfV1WaitStage(busy: Boolean, elapsedMs: Long): WfV1WaitStage = when {
    !busy -> WfV1WaitStage.IDLE
    elapsedMs >= WF_EXPLAIN_MS -> WfV1WaitStage.EXPLAIN
    elapsedMs >= WF_BUSY_MS -> WfV1WaitStage.BUSY
    else -> WfV1WaitStage.LOCKED
}

/**
 * busy is set synchronously by the action owner. Two display changes only, no ticking
 * timer and no inferred failure. A new operation starts with a fresh generation.
 */
@Composable
internal fun rememberWfV1WaitStage(busy: Boolean, generation: Long): WfV1WaitStage {
    var stage by remember(busy, generation) { mutableStateOf(wfV1WaitStage(busy, 0)) }
    if (busy) {
        LaunchedEffect(generation) {
            delay(WF_BUSY_MS)
            stage = wfV1WaitStage(true, WF_BUSY_MS)
            delay(WF_EXPLAIN_MS - WF_BUSY_MS)
            stage = wfV1WaitStage(true, WF_EXPLAIN_MS)
        }
    }
    return stage
}

/** Applies only to repeatable, short-lived feedback. Required actions remain inline. */
@Composable
internal fun wfV1FeedbackTimeoutMillis(): Long {
    val recommended = LocalAccessibilityManager.current?.calculateRecommendedTimeoutMillis(
        WF_MIN_FEEDBACK_MS,
        containsIcons = true,
        containsText = true,
        containsControls = false,
    )
    return maxOf(WF_MIN_FEEDBACK_MS, recommended ?: 0L)
}

@Composable
internal fun WfV1WaitNotice(busy: Boolean, generation: Long, step: String) {
    if (!busy) return
    val stage = rememberWfV1WaitStage(busy, generation)
    val motion = LocalWfV1Motion.current
    Column(Modifier.animateContentSize(motion.spec(WfV1Transition.TAB))) {
        val label = when (stage) {
            WfV1WaitStage.BUSY -> stringResource(R.string.wf_motion_busy)
            WfV1WaitStage.EXPLAIN -> stringResource(R.string.wf_motion_waiting, step)
            else -> return@Column
        }
        Text(
            label,
            Modifier.semantics { liveRegion = LiveRegionMode.Polite },
            style = MaterialTheme.typography.bodyMedium,
        )
    }
}

/** Only the non-sensitive setting confirmation is transient. Its result remains visible in the switch. */
@Composable
internal fun WfV1MotionSaved(generation: Long) {
    if (generation == 0L) return
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val motion = LocalWfV1Motion.current
    val timeout = wfV1FeedbackTimeoutMillis()
    var visible by remember(generation) { mutableStateOf(true) }
    if (!visible) return
    val alpha = remember(generation) { Animatable(0f) }
    LaunchedEffect(generation, epoch, motion, timeout) {
        if (epoch != null) {
            alpha.animateTo(1f, motion.spec(WfV1Transition.FEEDBACK))
            delay(timeout)
            if (!motion.reduced) alpha.animateTo(0f, tween(WF_FEEDBACK_EXIT_MS, easing = WfV1Motion.curveOut))
        }
        visible = false
    }
    if (epoch != null) Text(
        stringResource(R.string.wf_motion_saved),
        Modifier.graphicsLayer { this.alpha = if (motion.reduced) 1f else alpha.value }
            .semantics { liveRegion = LiveRegionMode.Polite },
        style = MaterialTheme.typography.bodyMedium,
    )
}
