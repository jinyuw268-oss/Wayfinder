package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.DrawableRes
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.Dp
import org.wayfinder.remote.p0.R

/** Keep the launcher artwork's original brand blue and two-color needle in both themes. */
@Composable
internal fun WfV1Compass(size: Dp = WfV1Size.compass) {
    Image(
        painter = painterResource(R.drawable.wayfinder_launcher),
        contentDescription = null,
        modifier = Modifier.size(size),
    )
}

@DrawableRes
internal fun wfV1NavigationIcon(value: WfPage): Int = when (value) {
    WfPage.HOME -> R.drawable.wf_v1_ic_nav_home
    WfPage.ROUTES -> R.drawable.wf_v1_ic_nav_routes
    WfPage.TERMINALS -> R.drawable.wf_v1_ic_nav_terminals
    WfPage.SUBSCRIPTIONS -> R.drawable.wf_v1_ic_nav_subscriptions
    WfPage.SETTINGS -> R.drawable.wf_v1_ic_nav_settings
}

@DrawableRes
internal fun wfV1StatusIcon(value: WfV1StatusMark): Int = when (value) {
    WfV1StatusMark.CHECK -> R.drawable.wf_v1_ic_status_check
    WfV1StatusMark.BLOCK -> R.drawable.wf_v1_ic_status_block
    WfV1StatusMark.MINUS -> R.drawable.wf_v1_ic_status_minus
    WfV1StatusMark.PAUSE -> R.drawable.wf_v1_ic_status_pause
    WfV1StatusMark.SHIELD -> R.drawable.wf_v1_ic_status_shield
    WfV1StatusMark.QUESTION -> R.drawable.wf_v1_ic_status_question
}

/** Supply a localized description for a standalone icon. Pass null next to its visible label. */
@Composable
internal fun WfV1Icon(
    @DrawableRes drawable: Int,
    color: Color,
    contentDescription: String?,
    modifier: Modifier = Modifier,
    size: Dp = WfV1Size.inlineIcon,
) {
    Icon(
        painter = painterResource(drawable),
        contentDescription = contentDescription,
        modifier = modifier.size(size),
        tint = color,
    )
}
