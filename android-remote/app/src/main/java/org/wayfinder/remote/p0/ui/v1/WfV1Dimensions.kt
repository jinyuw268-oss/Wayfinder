package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Shapes
import androidx.compose.ui.unit.dp

internal object WfV1Space {
    val iconGap = 4.dp
    val actionGap = 8.dp
    val rowGap = 12.dp
    val cardInset = 16.dp
    val heroInset = 20.dp
    val sectionGap = 24.dp
    val pageGap = 32.dp
    val emptyInset = 40.dp
}

internal object WfV1Size {
    val minTap = 48.dp
    val gutter = 16.dp
    val row = 72.dp
    val appBar = 56.dp
    val nav = 68.dp
    val rail = 80.dp
    val maxColumn = 560.dp
    val medium = 600.dp
    val expanded = 840.dp

    val singleRow = 56.dp
    val iconTile = 38.dp
    val compass = 32.dp
    val navigationIcon = 24.dp
    val inlineIcon = 20.dp
    val statusIcon = 16.dp
}

internal object WfV1Radius {
    val control = 8.dp
    val card = 12.dp
    val sheet = 24.dp
    val pill = 999.dp
    val hero = 16.dp

    val sheetShape = RoundedCornerShape(topStart = sheet, topEnd = sheet)
    val pillShape = RoundedCornerShape(pill)
    val shapes = Shapes(
        extraSmall = RoundedCornerShape(control),
        small = RoundedCornerShape(control),
        medium = RoundedCornerShape(card),
        large = RoundedCornerShape(hero),
        extraLarge = RoundedCornerShape(sheet),
    )
}

internal object WfV1Elevation {
    val flat = 0.dp
    val card = 1.dp
    val sheet = 3.dp
}
