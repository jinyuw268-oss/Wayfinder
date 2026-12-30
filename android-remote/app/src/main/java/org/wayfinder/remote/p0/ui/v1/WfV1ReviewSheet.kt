package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.compose.ui.window.SecureFlagPolicy

internal enum class WfReviewMode { SHEET, PAGE }

/** Short previews reserve space for the heading and actions. Large text in a
 * landscape window gets a whole page, including when a keyboard reduces space. */
internal fun wfReviewMode(fullPage: Boolean, windowHeight: Int, fontScale: Float): WfReviewMode =
    if (fullPage || windowHeight < 400 || (fontScale >= 1.3f && windowHeight < 560))
        WfReviewMode.PAGE else WfReviewMode.SHEET

// At 320 dp a few dozen wide characters already span several lines.
// This estimate only chooses a container. Neither mode truncates the content.
internal fun wfReviewNeedsPage(count: Int, vararg values: String): Boolean =
    count > 1 || values.sumOf { it.codePointCount(0, it.length) } > 80 ||
        values.sumOf { it.count { ch -> ch == '\n' } } >= 4

internal data class WfReviewBounds(val top: Int, val bottom: Int)

internal fun wfReviewBounds(available: Int): WfReviewBounds {
    val height = available.coerceAtLeast(0)
    return WfReviewBounds(minOf(height / 4, 160), minOf(height * 2 / 5, 280))
}

private val LocalDismissReview = staticCompositionLocalOf<(() -> Unit)?> { null }

/** For passive close buttons only. Explicit decisions keep their own intent. */
@Composable
internal fun wfReviewDismiss(close: () -> Unit): () -> Unit = LocalDismissReview.current ?: close

/** Dismissal notifies the owner immediately. Only that owner can remove a review. */
@Composable
internal fun WfReviewSheet(
    @StringRes title: Int,
    close: () -> Unit,
    fullPage: Boolean = false,
    actions: @Composable ColumnScope.() -> Unit,
    step: Int = title,
    immediate: Boolean = false,
    busy: Boolean = false,
    content: @Composable ColumnScope.() -> Unit,
) {
    val host = LocalWfReviewHost.current
    if (host?.active == false) return
    val palette = LocalWfV1Palette.current
    val instant = immediate || LocalWfV1Motion.current.reduced
    val token = remember(host) { Any() }
    val shade = wfReviewScrim(palette.onBrand != Color.White)
    val panel = remember(token, shade) { WfReviewPanel(shade, instant) }
    var requested by remember(token) { mutableStateOf(false) }
    DisposableEffect(host, token) {
        host?.enter(token)
        onDispose { host?.removed(token) }
    }
    if (requested) {
        // A controller can decline the close, for example to confirm a dirty form.
        // Never replay that request when an unrelated event later removes the UI.
        SideEffect {
            host?.request(token, null)
            requested = false
        }
    }
    val dismiss: () -> Unit = {
        if (!requested) {
            requested = true
            host?.request(token, if (instant) null else panel.frame())
            close()
        }
    }
    Dialog(
        onDismissRequest = dismiss,
        properties = DialogProperties(
            usePlatformDefaultWidth = false, decorFitsSystemWindows = false,
            securePolicy = SecureFlagPolicy.SecureOn, dismissOnClickOutside = false,
        ),
    ) {
        val provider = LocalView.current.parent as? DialogWindowProvider
        DisposableEffect(provider) {
            // This dialog draws its own backdrop. Keep the host activity unchanged.
            provider?.window?.setDimAmount(0f)
            provider?.window?.setWindowAnimations(0)
            onDispose {}
        }
        val window = rememberWfV1Window()
        CompositionLocalProvider(LocalDismissReview provides dismiss) {
            val backdrop = Modifier.fillMaxSize().drawBehind {
                if (fullPage) drawRect(palette.background)
                else drawRect(Color.Black, alpha = if (instant) shade else panel.dim())
            }
            BoxWithConstraints(backdrop.wfV1SafeDrawing(window)) {
                val mode = wfReviewMode(fullPage, maxHeight.value.toInt(), LocalDensity.current.fontScale)
                val page = mode == WfReviewMode.PAGE
                WfReviewBack(if (page) null else panel, step, instant, dismiss)
                if (page) {
                    SideEffect { panel.bounds = null }
                    Surface(Modifier.fillMaxSize(), color = palette.background, contentColor = palette.ink) {
                        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
                            WfReviewBody(title, step, true, instant, busy, actions, content)
                        }
                    }
                } else {
                    WfReviewEntrance(panel, instant)
                    Box(
                        Modifier.matchParentSize()
                            .clickable(remember { MutableInteractionSource() }, indication = null, onClick = dismiss)
                            .clearAndSetSemantics {},
                    )
                    Box(
                        Modifier.align(Alignment.BottomCenter)
                            .widthIn(max = WfV1Size.maxColumn).fillMaxWidth()
                            .heightIn(max = maxHeight * 0.92f)
                            .onGloballyPositioned { panel.bounds = it.wfReviewScreenBounds() },
                    ) {
                        Surface(
                            Modifier.fillMaxWidth()
                                .graphicsLayer { translationY = if (instant) 0f else size.height * (1f - panel.open()) }
                                .wfReviewSurface(palette),
                            color = Color.Transparent, contentColor = palette.ink,
                        ) {
                            Column(Modifier.fillMaxWidth()) {
                                WfReviewHandle(panel, step, instant, dismiss)
                                WfReviewBody(title, step, false, instant, busy, actions, content)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun WfReviewBody(
    @StringRes title: Int,
    step: Int,
    fullPage: Boolean,
    immediate: Boolean,
    busy: Boolean,
    actions: @Composable ColumnScope.() -> Unit,
    content: @Composable ColumnScope.() -> Unit,
) {
    val heading = stringResource(title)
    var appeared by remember { mutableStateOf(false) }
    val enter = remember(step) { appeared && !immediate }
    SideEffect { appeared = true }
    val transition = if (enter && !immediate) WfV1Transition.FEEDBACK else WfV1Transition.IMMEDIATE
    BoxWithConstraints(Modifier.widthIn(max = WfV1Size.maxColumn).fillMaxWidth().semantics { paneTitle = heading }) {
        val bounds = wfReviewBounds(maxHeight.value.toInt())
        val focus = remember { FocusRequester() }
        val titleScroll = rememberScrollState()
        val section = Modifier.fillMaxWidth()
        val inset = Modifier.padding(horizontal = WfV1Space.cardInset, vertical = WfV1Space.actionGap)
        Column(section) {
            Column(section.heightIn(max = bounds.top.dp).verticalScroll(titleScroll).then(inset)) {
                WfSectionTitle(title, Modifier.focusRequester(focus).focusable())
            }
            // Replacing the step drops the previous content before starting the fade.
            key(step) {
                Column(
                    section.weight(1f, fill = fullPage).verticalScroll(rememberScrollState())
                        .then(inset).wfV1Arrival(step.toLong(), transition),
                    verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap),
                    content = content,
                )
                HorizontalDivider(color = LocalWfV1Palette.current.line)
                Column(
                    section.heightIn(max = bounds.bottom.dp).verticalScroll(rememberScrollState()).then(inset),
                    verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap),
                ) {
                    WfV1WaitNotice(busy, step.toLong(), heading)
                    actions()
                }
            }
        }
        LaunchedEffect(title, step) {
            titleScroll.scrollTo(0)
            focus.requestFocus()
        }
    }
}
