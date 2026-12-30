package org.wayfinder.remote.p0.ui.v1

import kotlin.math.floor

/** Measured in the current window, after system bars, the keyboard and known obstructions. */
internal data class WfV1Layout(
    val rail: Boolean,
    val splitDetail: Boolean,
    val gutterDp: Int,
    val showNavIcons: Boolean,
    val inlineOfflineNotice: Boolean,
    val stackHeader: Boolean,
    val inlineHeader: Boolean,
    val listWidthDp: Int,
    val splitMaxWidthDp: Int,
    val bottomMaxHeightDp: Float,
    val tabMinWidthDp: Float,
    val transactionMaxHeightDp: Float,
)

internal data class WfV1Chrome(
    val headerDp: Float = 0f,
    val noticeDp: Float = 0f,
    val bottomDp: Float = 0f,
    val transactionDp: Float = 0f,
)

private const val MIN_LIST_DP = 320
private const val MAX_LIST_DP = 380
private const val MIN_DETAIL_DP = 360

internal fun wfV1Layout(
    widthDp: Float,
    heightDp: Float,
    fontScale: Float,
    chrome: WfV1Chrome = WfV1Chrome(),
    obstructed: Boolean = false,
): WfV1Layout {
    val width = widthDp.coerceAtLeast(0f)
    val height = heightDp.coerceAtLeast(0f)
    val compact = width < MIN_DETAIL_DP
    val large = fontScale >= 1.3f
    val rail = width >= WfV1Size.medium.value
    val gutter = WfV1Size.gutter.value
    val nav = WfV1Size.nav.value
    val row = WfV1Size.row.value
    val gap = WfV1Space.rowGap.value
    val tap = WfV1Size.minTap.value
    val header = maxOf(WfV1Size.appBar.value, chrome.headerDp)

    // Even with an IME in a split window, share the remaining space between
    // scrollable tabs and the body. Preserve a whole row when it can fit.
    val bannerMax = maxOf(tap, height / 4).coerceAtMost(minOf(tap * 3, height / 3))
    val available = height - chrome.transactionDp.coerceIn(0f, bannerMax)
    val bottomMax = if (rail) 0f else available - minOf(row, available / 2)
    val bottom = maxOf(nav, chrome.bottomDp).coerceAtMost(bottomMax)
    val body = available - bottom - header
    val bodyPadding = WfV1Space.actionGap.value + WfV1Space.sectionGap.value
    val rowAndAction = bodyPadding + row + gap + tap
    val comparison = rowAndAction + gap + row
    val inlineHeader = body < rowAndAction
    val inlineNotice = large || body - chrome.noticeDp < comparison
    val railFits = height >= WfPage.entries.size * nav
    val room = body - if (inlineNotice) 0f else chrome.noticeDp

    val spacing = WfV1Space.sectionGap.value
    val maxWidth = MAX_LIST_DP + spacing + WfV1Size.maxColumn.value + 2 * gutter
    val columns = minOf(maxWidth, width - WfV1Size.rail.value) - 2 * gutter - spacing
    val split = !obstructed && !large && railFits && room >= comparison &&
        width >= WfV1Size.expanded.value && columns >= MIN_LIST_DP + MIN_DETAIL_DP
    val listWidth = if (split) {
        floor(columns / 2).coerceIn(MIN_LIST_DP.toFloat(), minOf(MAX_LIST_DP.toFloat(), columns - MIN_DETAIL_DP)).toInt()
    } else 0

    return WfV1Layout(
        rail = rail,
        splitDetail = split,
        gutterDp = gutter.toInt(),
        showNavIcons = if (rail) railFits || !large else !inlineHeader && fontScale < 1.8f && !(compact && large),
        inlineOfflineNotice = inlineNotice,
        stackHeader = compact && large,
        inlineHeader = inlineHeader,
        listWidthDp = listWidth,
        splitMaxWidthDp = maxWidth.toInt(),
        bottomMaxHeightDp = bottomMax,
        tabMinWidthDp = tap,
        transactionMaxHeightDp = bannerMax,
    )
}
