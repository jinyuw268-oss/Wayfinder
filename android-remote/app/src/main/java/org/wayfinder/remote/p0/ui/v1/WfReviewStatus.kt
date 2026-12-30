package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics

/** Announce a change of outcome without replaying the object, reference or ticking clock. */
@Composable
internal fun WfReviewStatus(text: String, alert: Boolean) {
    val modifier = if (alert) Modifier.semantics { liveRegion = LiveRegionMode.Polite } else Modifier
    Text(text, modifier)
}
