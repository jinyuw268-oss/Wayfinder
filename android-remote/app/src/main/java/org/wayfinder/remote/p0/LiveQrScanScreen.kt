package org.wayfinder.remote.p0

import android.view.TextureView
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import org.wayfinder.remote.p0.ui.v1.LocalWfV1Palette
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.WfV1Size
import org.wayfinder.remote.p0.ui.v1.WfV1Space
import org.wayfinder.remote.p0.ui.v1.WfV1Theme
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Window
import org.wayfinder.remote.p0.ui.v1.wfV1PredictiveBack
import org.wayfinder.remote.p0.ui.v1.wfV1SafeDrawing

@Composable
internal fun LiveQrScanScreen(request: LiveQrRequest, appearance: WfV1Appearance) {
    WfV1Theme(appearance) {
        key(request) {
            Surface(Modifier.fillMaxSize().wfV1PredictiveBack(true, 0L, request.close),
                color = LocalWfV1Palette.current.background) {
                val window = rememberWfV1Window()
                BoxWithConstraints(
                    Modifier.fillMaxSize().wfV1SafeDrawing(window).padding(WfV1Space.cardInset),
                    contentAlignment = Alignment.Center,
                ) {
                    val wide = maxWidth > maxHeight && maxWidth >= WfV1Size.maxColumn
                    val side = if (wide) minOf(maxHeight, maxWidth * 0.48f, WfV1Size.maxColumn)
                        else minOf(maxWidth, maxHeight * 0.58f, WfV1Size.maxColumn)
                    if (wide) {
                        Row(horizontalArrangement = Arrangement.spacedBy(WfV1Space.sectionGap),
                            verticalAlignment = Alignment.CenterVertically) {
                            ScanPreview(request, Modifier.size(side))
                            ScanActions(request, Modifier.widthIn(max = WfV1Size.maxColumn)
                                .verticalScroll(rememberScrollState()))
                        }
                    } else {
                        Column(Modifier.widthIn(max = WfV1Size.maxColumn),
                            verticalArrangement = Arrangement.spacedBy(WfV1Space.cardInset),
                            horizontalAlignment = Alignment.CenterHorizontally) {
                            ScanPreview(request, Modifier.size(side))
                            ScanActions(request, Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()))
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ScanActions(request: LiveQrRequest, modifier: Modifier) {
    val p = LocalWfV1Palette.current
    Column(modifier, verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
        Text(stringResource(R.string.wf_scan_title), Modifier.semantics { heading() },
            style = MaterialTheme.typography.titleLarge)
        val issue = request.issue
        Text(stringResource(issue?.explanation ?: R.string.wf_scan_aim),
            Modifier.semantics { liveRegion = LiveRegionMode.Polite },
            color = if (issue == null) p.sub else p.warn, style = MaterialTheme.typography.bodyLarge)
        WfAction(R.string.wf_setup_photo, primary = false, onClick = request.photo)
        WfAction(R.string.wf_v1f_back, primary = false, onClick = request.close)
    }
}

@Composable
private fun ScanPreview(request: LiveQrRequest, modifier: Modifier) {
    val palette = LocalWfV1Palette.current
    var texture by remember { mutableStateOf<TextureView?>(null) }
    val focus = LocalWindowInfo.current.isWindowFocused
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    Box(modifier.clip(MaterialTheme.shapes.large).background(palette.heroB)) {
        AndroidView(factory = { context -> TextureView(context).also { texture = it } },
            modifier = Modifier.fillMaxSize())
        Canvas(Modifier.fillMaxSize()) {
            val edge = WfV1Space.cardInset.toPx()
            val length = size.minDimension * 0.085f
            for (x in listOf(edge, size.width - edge)) for (y in listOf(edge, size.height - edge)) {
                val corner = Offset(x, y)
                val horizontal = Offset(if (x == edge) length else -length, 0f)
                val vertical = Offset(0f, if (y == edge) length else -length)
                drawLine(palette.heroDot, corner, corner + horizontal, 3.dp.toPx())
                drawLine(palette.heroDot, corner, corner + vertical, 3.dp.toPx())
            }
        }
    }
    val view = texture ?: return
    if (!focus) return
    DisposableEffect(view, lifecycle, request) {
        var camera: LiveQrCamera? = null
        fun release() {
            camera?.close()
            camera = null
        }
        val listener = LifecycleEventObserver { _, _ ->
            if (!lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) release()
            else if (camera == null) {
                camera = LiveQrCamera(view, request.read, request.fail)
                camera?.start()
            }
        }
        lifecycle.addObserver(listener)
        onDispose {
            lifecycle.removeObserver(listener)
            release()
        }
    }
}
