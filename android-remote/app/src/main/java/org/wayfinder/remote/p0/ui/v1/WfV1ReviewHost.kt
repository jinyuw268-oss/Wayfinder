package org.wayfinder.remote.p0.ui.v1

import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.absoluteOffset
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.AbsoluteAlignment
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.isSpecified
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionOnScreen
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.IntRect
import kotlin.math.roundToInt

/** The only data passed across dismissal is the surface geometry and its visual progress. */
internal data class WfReviewFrame(val bounds: IntRect, val open: Float, val shade: Float)

internal class WfReviewHostState(val active: Boolean) {
    private var visible: Any? = null
    private var requested: WfReviewFrame? = null
    private var allowed = true
    var exit by mutableStateOf<WfReviewFrame?>(null)
        private set

    fun boundary(allowed: Boolean) {
        this.allowed = allowed
        if (!allowed) {
            requested = null
            exit = null
        }
    }

    fun enter(token: Any) {
        visible = token
        requested = null
        exit = null
    }

    fun request(token: Any, frame: WfReviewFrame?) {
        if (visible === token && allowed && active) requested = frame
    }

    fun removed(token: Any) {
        if (visible !== token) return
        visible = null
        exit = requested?.takeIf { allowed && active }
        requested = null
    }

    fun finished(frame: WfReviewFrame) {
        if (exit === frame) exit = null
    }
}

internal val LocalWfReviewHost = staticCompositionLocalOf<WfReviewHostState?> { null }

/** Also stop a passive exit transition when the workspace loses its current authority. */
@Composable
internal fun WfV1ReviewBoundary(allowed: Boolean) {
    val host = LocalWfReviewHost.current ?: return
    SideEffect { host.boundary(allowed) }
    DisposableEffect(host) { onDispose { host.boundary(false) } }
}

internal fun LayoutCoordinates.wfReviewScreenBounds(): IntRect? {
    val position = positionOnScreen()
    if (!position.isSpecified || size.width <= 0 || size.height <= 0) return null
    val left = position.x.roundToInt()
    val top = position.y.roundToInt()
    return IntRect(left, top, left + size.width, top + size.height)
}

internal fun Modifier.wfReviewSurface(palette: WfV1Palette): Modifier =
    shadow(WfV1Elevation.sheet, WfV1Radius.sheetShape, clip = true).background(palette.background)

@Composable
internal fun WfReviewGrip(modifier: Modifier = Modifier) {
    Box(modifier.fillMaxWidth().height(WfV1Size.minTap), contentAlignment = Alignment.Center) {
        Box(Modifier.width(WfV1Space.pageGap).height(WfV1Space.iconGap)
            .background(LocalWfV1Palette.current.muted, WfV1Radius.pillShape))
    }
}

@Composable
internal fun WfReviewHost(content: @Composable () -> Unit) {
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val host = remember(epoch) { WfReviewHostState(active = epoch != null) }
    val motion = LocalWfV1Motion.current
    var area by remember { mutableStateOf<IntRect?>(null) }
    CompositionLocalProvider(LocalWfReviewHost provides host) {
        Box(Modifier.fillMaxSize().onGloballyPositioned { area = it.wfReviewScreenBounds() }) {
            content()
            val frame = host.exit
            val window = area
            if (frame != null && window != null && !motion.reduced) {
                ReviewDeparture(frame, window, host)
            } else if (frame != null) {
                SideEffect { host.finished(frame) }
            }
        }
    }
}

/**
 * Continue the same backdrop, raised surface and grip. No dialog, slot,
 * semantics, focus, gesture or callback to the business owner survives here.
 */
@Composable
private fun BoxScope.ReviewDeparture(frame: WfReviewFrame, window: IntRect, host: WfReviewHostState) {
    val motion = LocalWfV1Motion.current
    val remaining = remember(frame) { Animatable(1f) }
    LaunchedEffect(frame, host) {
        remaining.animateTo(0f, motion.spec(WfV1Transition.SHEET_OUT))
        host.finished(frame)
    }
    val palette = LocalWfV1Palette.current
    val density = LocalDensity.current
    val sheet = frame.bounds
    val width = with(density) { sheet.width.toDp() }
    val height = with(density) { sheet.height.toDp() }
    Box(Modifier.matchParentSize().clipToBounds(), contentAlignment = AbsoluteAlignment.TopLeft) {
        Box(Modifier.matchParentSize().graphicsLayer { alpha = frame.shade * remaining.value }.background(Color.Black))
        Box(
            Modifier.absoluteOffset { sheet.topLeft - window.topLeft }.requiredSize(width, height)
                .graphicsLayer {
                    translationY = size.height * (1f - frame.open * remaining.value)
                }.wfReviewSurface(palette),
        ) { WfReviewGrip() }
    }
}
