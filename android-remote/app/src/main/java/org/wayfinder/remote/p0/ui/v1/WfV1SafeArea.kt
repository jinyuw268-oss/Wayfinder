package org.wayfinder.remote.p0.ui.v1

import androidx.compose.ui.unit.IntRect

/** Physical pixels, relative to the safe window rather than the full display. */
internal data class WfV1Cut(
    val left: Int = 0,
    val top: Int = 0,
    val right: Int = 0,
    val bottom: Int = 0,
) {
    val present get() = left > 0 || top > 0 || right > 0 || bottom > 0
}

/**
 * Android supplies edge cutouts in window coordinates. Select a contiguous
 * unobscured pane, also accepting a separating obstruction inside the window.
 * System padding already applied by safeDrawing must not be applied twice.
 */
internal fun wfV1WindowCut(window: IntRect, obstructions: List<IntRect>): WfV1Cut {
    if (window.width <= 0 || window.height <= 0 || obstructions.isEmpty()) return WfV1Cut()
    val cuts = obstructions.filter {
        it.width > 0 && it.height > 0 && it.left < window.right && it.top < window.bottom &&
            it.right > window.left && it.bottom > window.top
    }.sortedBy { it.top }
    if (cuts.isEmpty()) return WfV1Cut()

    // A maximal pane starts and ends at an edge of the window or a cutout.
    // Consider all edges together. Greedy clipping can discard the only free
    // side if a second obstruction occupies the larger side of the first one.
    val starts = listOf(window.left) + cuts.map { it.right }.filter { it < window.right }
    val ends = listOf(window.right) + cuts.map { it.left }.filter { it > window.left }
    var pane = IntRect(window.left, window.top, window.left, window.top)
    fun consider(left: Int, top: Int, right: Int, bottom: Int) {
        val area = (right - left).toLong() * (bottom - top)
        if (area > pane.width.toLong() * pane.height) pane = IntRect(left, top, right, bottom)
    }
    for (left in starts) for (right in ends) {
        if (left >= right) continue
        var top = window.top
        for (cut in cuts) {
            if (cut.right <= left || cut.left >= right) continue
            if (cut.top > top) consider(left, top, right, cut.top)
            top = maxOf(top, cut.bottom)
            if (top >= window.bottom) break
        }
        if (top < window.bottom) consider(left, top, right, window.bottom)
    }
    return WfV1Cut(
        pane.left - window.left, pane.top - window.top,
        window.right - pane.right, window.bottom - pane.bottom,
    )
}
