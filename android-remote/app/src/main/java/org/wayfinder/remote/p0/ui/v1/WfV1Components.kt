package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import org.wayfinder.remote.p0.R

@Composable
internal fun WfContentCard(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Card(modifier.fillMaxWidth(), shape = MaterialTheme.shapes.medium,
        colors = CardDefaults.cardColors(containerColor = LocalWfV1Palette.current.surface),
        elevation = CardDefaults.cardElevation(defaultElevation = WfV1Elevation.card)) {
        Column(Modifier.fillMaxWidth().padding(WfV1Space.cardInset), verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap),
            content = content)
    }
}

@Composable
internal fun WfSectionTitle(@StringRes label: Int, modifier: Modifier = Modifier) {
    Text(stringResource(label), modifier.semantics { heading() }, style = MaterialTheme.typography.titleLarge)
}

@Composable
internal fun WfFieldValue(@StringRes label: Int, value: String, mono: Boolean = false) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
        Text(stringResource(label), color = LocalWfV1Palette.current.muted, style = MaterialTheme.typography.bodyMedium)
        Text(value, style = MaterialTheme.typography.titleMedium, fontFamily = if (mono) FontFamily.Monospace else null)
    }
}

@Composable
internal fun WfAction(
    @StringRes label: Int, enabled: Boolean = true, primary: Boolean = true,
    busy: Boolean = false, danger: Boolean = false, disabledReason: String? = null,
    focusRequester: FocusRequester? = null, onClick: () -> Unit,
) = WfAction(stringResource(label), enabled, primary, busy, danger, disabledReason, focusRequester, onClick)

@Composable
internal fun WfAction(
    label: String, enabled: Boolean = true, primary: Boolean = true,
    busy: Boolean = false, danger: Boolean = false, disabledReason: String? = null,
    focusRequester: FocusRequester? = null, onClick: () -> Unit,
) {
    // Block a second tap in the dispatch frame. The controller independently locks
    // each write through completion and checks its authority again on receipt.
    var dispatched by remember(label) { mutableStateOf(false) }
    LaunchedEffect(dispatched) {
        if (dispatched) {
            withFrameNanos { }
            dispatched = false
        }
    }
    val submit = {
        if (enabled && !busy && !dispatched) {
            dispatched = true
            onClick()
        }
    }
    val palette = LocalWfV1Palette.current
    val shape = MaterialTheme.shapes.small
    val press = remember { MutableInteractionSource() }
    val waiting = if (busy) stringResource(R.string.wf_motion_busy) else null
    val modifier = Modifier.fillMaxWidth().heightIn(min = WfV1Size.minTap).defaultMinSize(minWidth = WfV1Size.minTap)
        .then(if (focusRequester == null) Modifier else Modifier.focusRequester(focusRequester))
        .semantics { if (waiting != null) stateDescription = waiting }
    val text: @Composable () -> Unit = {
        Text(label, Modifier.wfV1PressVisual(press), style = MaterialTheme.typography.labelLarge)
    }
    if (primary) {
        val colors = if (danger) ButtonDefaults.buttonColors(containerColor = palette.bad, contentColor = palette.onBrand)
            else ButtonDefaults.buttonColors()
        Button(submit, modifier, enabled = enabled && !busy, shape = shape, colors = colors,
            interactionSource = press) { text() }
    } else {
        val colors = if (danger) ButtonDefaults.outlinedButtonColors(contentColor = palette.bad)
            else ButtonDefaults.outlinedButtonColors()
        OutlinedButton(submit, modifier, enabled = enabled && !busy, shape = shape, colors = colors,
            interactionSource = press) { text() }
    }
    if (!enabled && !busy && !disabledReason.isNullOrBlank()) {
        Text(disabledReason, color = palette.sub, style = MaterialTheme.typography.bodyMedium)
    }
}
