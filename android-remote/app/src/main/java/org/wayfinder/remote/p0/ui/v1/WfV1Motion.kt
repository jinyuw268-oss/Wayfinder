package org.wayfinder.remote.p0.ui.v1

import android.animation.ValueAnimator
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.FiniteAnimationSpec
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp

internal enum class WfV1Transition(val millis: Int, val exiting: Boolean = false) {
    PRESS(120), TAB(200), PUSH(240), POP(200, true), SHEET_IN(280), SHEET_OUT(200, true),
    FEEDBACK(160), IMMEDIATE(0),
}

@Immutable
internal data class WfV1Motion(val reduced: Boolean) {
    companion object {
        val standard = CubicBezierEasing(0.2f, 0f, 0f, 1f)
        val curveOut = CubicBezierEasing(0.4f, 0f, 1f, 1f)

        fun from(scale: Float, systemEnabled: Boolean, userReduced: Boolean): WfV1Motion =
            WfV1Motion(userReduced || !systemEnabled || !scale.isFinite() || scale <= 0f)
    }

    fun duration(transition: WfV1Transition) = if (reduced) 0 else transition.millis

    fun <T> spec(transition: WfV1Transition): FiniteAnimationSpec<T> {
        val duration = duration(transition)
        return if (duration == 0) snap() else tween(
            durationMillis = duration,
            easing = if (transition.exiting) curveOut else standard,
        )
    }

    fun pressScale(pressed: Boolean) = if (pressed && !reduced) 0.98f else 1f
}

internal val LocalWfV1Motion = staticCompositionLocalOf { WfV1Motion(reduced = true) }

@Composable
internal fun wfV1Motion(userReduced: Boolean): WfV1Motion {
    // Compose already scales nonzero durations. Applying the scale here would multiply twice.
    val scale = rememberCoroutineScope().coroutineContext[MotionDurationScale]?.scaleFactor ?: 1f
    return WfV1Motion.from(scale, ValueAnimator.areAnimatorsEnabled(), userReduced)
}

/** Place on the label or inner visual. The Material button owns the state layer and the full tap area. */
@Composable
internal fun Modifier.wfV1PressVisual(source: InteractionSource): Modifier {
    val motion = LocalWfV1Motion.current
    if (motion.reduced) return this
    val pressed by source.collectIsPressedAsState()
    val scale by animateFloatAsState(
        targetValue = motion.pressScale(pressed),
        animationSpec = motion.spec(WfV1Transition.PRESS),
        label = "button press",
    )
    return graphicsLayer { scaleX = scale; scaleY = scale }
}

/**
 * Only decorate the newly selected content. No outgoing composition, saved screen,
 * completion callback or delayed state mutation. Use IMMEDIATE for loss of authority.
 */
@Composable
internal fun Modifier.wfV1Arrival(
    generation: Long,
    transition: WfV1Transition,
): Modifier {
    val motion = LocalWfV1Motion.current
    val direction = if (LocalLayoutDirection.current == LayoutDirection.Ltr) 1 else -1
    val instant = motion.duration(transition) == 0
    val fraction = remember(generation, transition) { Animatable(if (instant) 1f else 0f) }
    LaunchedEffect(fraction, instant) {
        if (instant) fraction.snapTo(1f) else fraction.animateTo(1f, motion.spec(transition))
    }
    if (instant) return this
    return graphicsLayer {
        val remaining = 1f - fraction.value
        when (transition) {
            WfV1Transition.PUSH -> translationX = direction * 24.dp.toPx() * remaining
            WfV1Transition.POP -> translationX = -direction * 16.dp.toPx() * remaining
            WfV1Transition.SHEET_IN -> translationY = size.height * remaining
            else -> Unit
        }
        alpha = if (transition == WfV1Transition.SHEET_IN) 1f else fraction.value
    }
}
