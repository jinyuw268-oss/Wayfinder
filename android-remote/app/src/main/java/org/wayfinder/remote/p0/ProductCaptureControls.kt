package org.wayfinder.remote.p0

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss

@Composable
internal fun ProductPairTrigger(open: Boolean, waiting: Boolean, busy: Boolean, start: () -> Unit) {
    val trigger = rememberWfReviewTrigger(open, ready = !busy)
    WfAction(
        if (waiting) R.string.wf_access_check else R.string.wf_access_scan,
        primary = false, busy = busy, focusRequester = trigger, onClick = start,
    )
}

/** All retries return here for an explanation. No callback starts login or pairing. */
@Composable
internal fun ProductCaptureEntry(
    issue: ProductCaptureIssue?, busy: Boolean,
    onCamera: () -> Unit, onPhoto: () -> Unit, onSettings: () -> Unit,
    onManual: () -> Unit, close: () -> Unit,
) {
    val preferPhoto = issue == ProductCaptureIssue.NO_HANDLER || issue == ProductCaptureIssue.RESTRICTED ||
        issue == ProductCaptureIssue.SETTINGS_UNAVAILABLE
    WfReviewSheet(
        title = R.string.wf_v1f_scan_title, close = close, busy = busy,
        step = issue?.explanation ?: R.string.wf_v1f_scan_title,
        actions = {
            if (preferPhoto) WfAction(R.string.wf_access_open_photo, busy = busy, onClick = onPhoto)
            else WfAction(R.string.wf_access_open_camera, busy = busy, onClick = onCamera)
            WfAction(R.string.wf_v1f_back, primary = false, onClick = wfReviewDismiss(close))
        },
    ) {
        if (issue != null) WfSectionTitle(issue.explanation, Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        if (issue == ProductCaptureIssue.RESTRICTED ||
            issue == ProductCaptureIssue.UNAVAILABLE || issue == ProductCaptureIssue.SETTINGS_UNAVAILABLE)
            WfAction(R.string.wf_access_open_settings, primary = false, busy = busy, onClick = onSettings)
        if (!preferPhoto) WfAction(R.string.wf_access_open_photo, primary = false, busy = busy, onClick = onPhoto)
        else if (issue != ProductCaptureIssue.NO_HANDLER)
            WfAction(R.string.wf_access_open_camera, primary = false, busy = busy, onClick = onCamera)
        Text(stringResource(R.string.wf_access_privacy))
        if (issue == ProductCaptureIssue.EXPIRED || issue == ProductCaptureIssue.OTHER_CODE)
            WfAction(R.string.wf_access_manual, primary = false, busy = busy, onClick = onManual)
    }
}
