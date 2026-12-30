package org.wayfinder.remote.p0.ui.v1

import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntRect
import kotlinx.coroutines.launch
import org.wayfinder.remote.p0.R

internal fun wfReviewDragCloses(travel: Float, height: Int): Boolean =
    height > 0 && travel.isFinite() && travel >= height / 2f

internal fun wfReviewScrim(dark: Boolean): Float = if (dark) 0.55f else 0.40f

/** Presentation state only. No review data or action closures. */
internal class WfReviewPanel(val shade: Float, immediate: Boolean) {
    val entrance = Animatable(if (immediate) 1f else 0f)
    val backdrop = Animatable(if (immediate) 1f else 0f)
    var bounds: IntRect? = null
    var pull by mutableFloatStateOf(0f)

    fun open() = entrance.value * (1f - pull.coerceIn(0f, 1f))
    fun dim() = shade * backdrop.value * (1f - pull.coerceIn(0f, 1f))
    fun frame() = bounds?.let { WfReviewFrame(it, open(), dim()) }
}

@Composable
internal fun WfReviewEntrance(panel: WfReviewPanel, immediate: Boolean) {
    val motion = LocalWfV1Motion.current
    LaunchedEffect(panel, immediate) {
        if (immediate) {
            panel.entrance.snapTo(1f)
            panel.backdrop.snapTo(1f)
        } else {
            launch { panel.backdrop.animateTo(1f, motion.spec(WfV1Transition.FEEDBACK)) }
            panel.entrance.animateTo(1f, motion.spec(WfV1Transition.SHEET_IN))
        }
    }
}

/** A return can dismiss the current panel only. The system cancels an abandoned gesture. */
@Composable
internal fun WfReviewBack(panel: WfReviewPanel?, step: Int, immediate: Boolean, dismiss: () -> Unit) {
    val identity = remember(panel, step, immediate) { Any() }
    val latest by rememberUpdatedState(identity)
    val close by rememberUpdatedState(dismiss)
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    PredictiveBackHandler(enabled = epoch != null) { events ->
        var end = 0f
        val accepted = wfV1FollowBack(
            active = { identity === latest && foreground.current(epoch) },
            reduced = { immediate },
            show = { panel?.pull = it },
        ) { frame ->
            events.collect { event ->
                val amount = if (event.progress.isFinite()) event.progress.coerceIn(0f, 1f) else 0f
                end = if (immediate) 0f else amount
                frame(amount, false)
            }
        }
        if (accepted && identity === latest && foreground.current(epoch)) {
            panel?.pull = end
            try {
                close()
            } finally {
                panel?.pull = 0f
            }
        }
    }
}

@Composable
internal fun WfReviewHandle(panel: WfReviewPanel, step: Int, immediate: Boolean, dismiss: () -> Unit) {
    val label = stringResource(R.string.wf_motion_close)
    val latest by rememberUpdatedState(dismiss)
    WfReviewGrip(
        Modifier.semantics { contentDescription = label }
            .pointerInput(panel, step, immediate) {
                var travel = 0f
                try {
                    detectVerticalDragGestures(
                        onDragStart = { travel = 0f },
                        onDragCancel = { panel.pull = 0f },
                        onDragEnd = {
                            if (wfReviewDragCloses(travel, panel.bounds?.height ?: 0)) latest()
                            panel.pull = 0f
                        },
                        onVerticalDrag = { change, dy ->
                            change.consume()
                            val height = panel.bounds?.height ?: 0
                            travel = (travel + dy).coerceIn(0f, height.toFloat())
                            if (!immediate && height > 0) panel.pull = travel / height
                        },
                    )
                } finally {
                    panel.pull = 0f
                }
            }.clickable(role = Role.Button, onClickLabel = label, onClick = dismiss),
    )
}
