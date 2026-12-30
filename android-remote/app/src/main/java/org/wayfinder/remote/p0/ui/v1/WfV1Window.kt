package org.wayfinder.remote.p0.ui.v1

import android.content.pm.PackageManager
import android.os.Build
import android.view.View
import android.view.WindowInsets as PlatformInsets
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.absolutePadding
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.onPlaced
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInWindow
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.IntRect
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

/** Only dimensions survive a recomposition. A dialog owns a separate instance. */
internal class WfV1Window(private val hingeSensor: Boolean) {
    var cut by mutableStateOf(WfV1Cut())
    var chrome by mutableStateOf(WfV1Chrome())

    fun layout(widthDp: Float, heightDp: Float, fontScale: Float) =
        wfV1Layout(widthDp, heightDp, fontScale, chrome, obstructed = hingeSensor || cut.present)
}

@Composable
internal fun rememberWfV1Window(): WfV1Window {
    val view = LocalView.current
    return remember(view) {
        // This feature says nothing about the hinge position or posture.
        // Prefer one scrolling column. Never guess a fold at the window center.
        val hinge = Build.VERSION.SDK_INT >= 30 &&
            view.context.packageManager.hasSystemFeature(PackageManager.FEATURE_SENSOR_HINGE_ANGLE)
        WfV1Window(hinge)
    }
}

private fun View.reportedCuts(): List<IntRect> {
    val insets = rootWindowInsets ?: return emptyList()
    val rects = if (Build.VERSION.SDK_INT >= 35) {
        insets.getBoundingRects(PlatformInsets.Type.displayCutout())
    } else {
        insets.displayCutout?.boundingRects.orEmpty()
    }
    return rects.map { IntRect(it.left, it.top, it.right, it.bottom) }
}

/** Apply once to the bounded root. Read maxWidth and maxHeight inside this modifier. */
@Composable
internal fun Modifier.wfV1SafeDrawing(window: WfV1Window): Modifier {
    val view = LocalView.current
    val cut = window.cut
    val safe = windowInsetsPadding(WindowInsets.safeDrawing)
        .imePadding()
        .onPlaced { coordinates ->
            val position = coordinates.positionInWindow()
            val left = position.x.roundToInt()
            val top = position.y.roundToInt()
            val bounds = IntRect(left, top, left + coordinates.size.width, top + coordinates.size.height)
            window.cut = wfV1WindowCut(bounds, view.reportedCuts())
        }
    // Rectangles are in physical coordinates, independent of reading direction.
    return with(LocalDensity.current) {
        safe.absolutePadding(cut.left.toDp(), cut.top.toDp(), cut.right.toDp(), cut.bottom.toDp())
    }
}

@Composable
internal fun Modifier.wfV1HeaderBounds(window: WfV1Window): Modifier {
    val density = LocalDensity.current.density
    return wrapContentHeight(Alignment.Top, unbounded = true).onSizeChanged {
        window.chrome = window.chrome.copy(headerDp = it.height / density)
    }
}

@Composable
internal fun Modifier.wfTransactionBounds(window: WfV1Window): Modifier {
    val density = LocalDensity.current.density
    return onSizeChanged { window.chrome = window.chrome.copy(transactionDp = it.height / density) }
}

@Composable
internal fun Modifier.wfV1NoticeBounds(window: WfV1Window): Modifier {
    val density = LocalDensity.current.density
    return wrapContentHeight(Alignment.Top, unbounded = true).onSizeChanged {
        window.chrome = window.chrome.copy(noticeDp = it.height / density)
    }
}

@Composable
internal fun Modifier.wfV1BottomBounds(window: WfV1Window, layout: WfV1Layout): Modifier {
    val density = LocalDensity.current.density
    return heightIn(max = layout.bottomMaxHeightDp.dp).verticalScroll(rememberScrollState()).onSizeChanged {
        window.chrome = window.chrome.copy(bottomDp = it.height / density)
    }
}
