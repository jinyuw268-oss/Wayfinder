package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.unit.dp
import org.wayfinder.remote.p0.P2Row

/**
 * Give the catalog a bounded viewport. The caller owns the search, filter and
 * per-page position. Header and footer scroll with the rows, including on a
 * short screen. Integer keys cannot collide with the validated string row IDs.
 */
@Composable
internal fun WfV1ObjectList(
    rows: List<P2Row>,
    state: LazyListState,
    modifier: Modifier = Modifier,
    header: @Composable () -> Unit = {},
    footer: @Composable () -> Unit = {},
    row: @Composable (P2Row) -> Unit,
) {
    val palette = LocalWfV1Palette.current
    LazyColumn(modifier.fillMaxSize(), state = state) {
        item(key = -1, contentType = "header") {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
                header()
            }
        }
        itemsIndexed(rows, key = { _, item -> item.id }, contentType = { _, _ -> "object" }) { index, item ->
            val first = index == 0
            val last = index == rows.lastIndex
            val top = if (first) WfV1Radius.card else 0.dp
            val bottom = if (last) WfV1Radius.card else 0.dp
            val shape = RoundedCornerShape(topStart = top, topEnd = top, bottomStart = bottom, bottomEnd = bottom)
            Column(
                Modifier.fillMaxWidth()
                    .padding(top = if (first) WfV1Space.rowGap else 0.dp, bottom = if (last) WfV1Space.rowGap else 0.dp)
                    .clip(shape).background(palette.surface)
                    .padding(
                        start = WfV1Space.cardInset, end = WfV1Space.cardInset,
                        top = if (first) WfV1Space.cardInset else 0.dp,
                        bottom = if (last) WfV1Space.cardInset else 0.dp,
                    ),
            ) {
                if (!first) HorizontalDivider(thickness = 1.dp, color = palette.line)
                row(item)
            }
        }
        item(key = -2, contentType = "footer") {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
                footer()
            }
        }
    }
}
