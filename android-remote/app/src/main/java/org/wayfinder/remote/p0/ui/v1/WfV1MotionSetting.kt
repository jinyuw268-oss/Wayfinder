package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import org.wayfinder.remote.p0.R

internal class WfV1MotionPreference(val reduced: Boolean, val request: (Boolean) -> Unit)

internal val LocalWfV1MotionPreference = staticCompositionLocalOf<WfV1MotionPreference?> { null }

/** A single switch target. Its state is legible without color or motion. */
@Composable
internal fun WfV1MotionSetting(modifier: Modifier = Modifier) {
    val preference = LocalWfV1MotionPreference.current ?: return
    val changed = rememberWfV1SelectionFeedback()
    val palette = LocalWfV1Palette.current
    val enabled = preference.reduced
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    var previous by remember(epoch) { mutableStateOf(enabled) }
    var revision by remember(epoch) { mutableLongStateOf(0L) }
    // Feedback follows an accepted change. Restoring a preference is silent.
    LaunchedEffect(enabled, epoch) {
        if (foreground.current(epoch) && enabled != previous) {
            previous = enabled
            revision++
            changed(true)
        }
    }
    Column(modifier.fillMaxWidth()) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = WfV1Size.minTap)
                .toggleable(value = enabled, role = Role.Switch) {
                    if (foreground.current(epoch) && it != enabled) preference.request(it)
                }
                .padding(vertical = WfV1Space.actionGap),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(WfV1Space.actionGap),
        ) {
            Text(stringResource(R.string.wf_motion_reduced), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
            Text(
                stringResource(if (enabled) R.string.wf_motion_enabled else R.string.wf_motion_disabled),
                Modifier.clearAndSetSemantics {}
                    .background(if (enabled) palette.tint else palette.neutralBg, WfV1Radius.pillShape)
                    .padding(horizontal = WfV1Space.actionGap, vertical = WfV1Space.iconGap),
                color = if (enabled) palette.brandText else palette.neutral,
                style = MaterialTheme.typography.labelLarge,
            )
        }
        WfV1MotionSaved(revision)
    }
}
