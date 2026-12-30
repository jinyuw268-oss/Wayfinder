package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material3.HorizontalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp

/** Logical distance from the start. horizontalScroll accounts for RTL. */
internal fun wfV1TabScroll(viewport: Int, total: Int, count: Int, selected: Int): Int {
    if (viewport <= 0 || total <= viewport || count <= 0) return 0
    val index = selected.coerceIn(0, count - 1)
    val center = (2L * index + 1) * total / (2L * count)
    return (center.toInt() - viewport / 2).coerceIn(0, total - viewport)
}

/** Each tab can wrap its label and remains independently selectable in a narrow split window. */
@Composable
internal fun WfV1BottomTabs(
    layout: WfV1Layout,
    selectedIndex: Int,
    tab: @Composable (index: Int, modifier: Modifier) -> Unit,
) {
    val palette = LocalWfV1Palette.current
    val count = WfPage.entries.size
    val scroll = rememberScrollState()
    Column(Modifier.fillMaxWidth().background(palette.surface)) {
        HorizontalDivider(color = palette.line)
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val viewport = constraints.maxWidth
            val density = LocalDensity.current
            val total = maxOf(viewport, count * with(density) { layout.tabMinWidthDp.dp.roundToPx() })
            val width = with(density) { total.toDp() }
            Row(
                Modifier.horizontalScroll(scroll).width(width).selectableGroup(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                repeat(count) { index ->
                    tab(index, Modifier.weight(1f).heightIn(min = WfV1Size.nav))
                }
            }
            LaunchedEffect(viewport, total, selectedIndex) {
                scroll.scrollTo(wfV1TabScroll(viewport, total, count, selectedIndex))
            }
        }
    }
}
