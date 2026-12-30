package org.wayfinder.remote.p0.ui.v1

import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.background
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role

/** The entire option is one target. The indicator follows the row's motion and has no separate action. */
@Composable
internal fun WfRadioOption(
    label: String, selected: Boolean, modifier: Modifier = Modifier, enabled: Boolean = true,
    centered: Boolean = false, choose: () -> Unit,
) {
    val palette = LocalWfV1Palette.current
    val press = remember { MutableInteractionSource() }
    val change = rememberWfItemChange(label, selected, ::wfChoiceChange)
    val color by animateColorAsState(
        if (selected) palette.tint else palette.surface,
        LocalWfV1Motion.current.spec(WfV1Transition.FEEDBACK), label = "option selection",
    )
    Box(
        modifier.sizeIn(minWidth = WfV1Size.minTap, minHeight = WfV1Size.minTap)
            .clip(RoundedCornerShape(WfV1Radius.control)).background(color)
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton,
                interactionSource = press, indication = LocalIndication.current, onClick = choose)
            .padding(horizontal = WfV1Space.iconGap, vertical = WfV1Space.iconGap),
        contentAlignment = if (centered) Alignment.Center else Alignment.CenterStart,
    ) {
        Row(
            Modifier.wfItemArrival(change, if (selected) 1L else 0L),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(WfV1Space.iconGap),
        ) {
            key(selected) { RadioButton(selected = selected, onClick = null, enabled = enabled) }
            Text(label, Modifier.weight(1f, fill = false).wfV1PressVisual(press),
                color = if (selected) palette.brandText else palette.sub, style = MaterialTheme.typography.labelLarge)
        }
    }
}
