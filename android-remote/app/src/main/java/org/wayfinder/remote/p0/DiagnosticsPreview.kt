package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.referentialEqualityPolicy
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextDirection
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss

internal enum class DiagnosticPreviewIntent { PREVIEW, SAVE, CLOSE }

/** The chooser and an earlier in-progress write have lifetimes independent of this preview. */
internal fun DiagnosticExportDisplay.allows(intent: DiagnosticPreviewIntent): Boolean = when (intent) {
    DiagnosticPreviewIntent.PREVIEW -> payload == null
    DiagnosticPreviewIntent.SAVE -> payload != null && canSave && !waiting
    DiagnosticPreviewIntent.CLOSE -> payload != null
}

@StringRes
internal fun diagnosticNoticeLabel(notice: DiagnosticExportNotice?, previous: Boolean = false): Int? =
    if (previous) when (notice) {
        DiagnosticExportNotice.SAVED -> R.string.wf_diagnostic_previous_saved
        DiagnosticExportNotice.WRITE_FAILED -> R.string.wf_diagnostic_previous_failed
        else -> null
    } else when (notice) {
        null, DiagnosticExportNotice.NONE -> null
        DiagnosticExportNotice.REPREVIEW -> R.string.wf_diagnostic_repreview
        DiagnosticExportNotice.CLOSED -> R.string.wf_diagnostic_closed
        DiagnosticExportNotice.CANCELED -> R.string.wf_diagnostic_canceled
        DiagnosticExportNotice.CHOOSER_FAILED -> R.string.wf_diagnostic_chooser_failed
        DiagnosticExportNotice.SAVED -> R.string.wf_diagnostic_saved
        DiagnosticExportNotice.WRITE_FAILED -> R.string.wf_diagnostic_write_failed
    }

@Composable
private fun DiagnosticExportNotices(view: DiagnosticExportDisplay) {
    val feedback = Modifier.semantics { liveRegion = LiveRegionMode.Polite }
    if (view.waiting) Text(stringResource(R.string.wf_diagnostic_saving), feedback)
    diagnosticNoticeLabel(view.notice)?.let { Text(stringResource(it), feedback) }
    diagnosticNoticeLabel(view.previousWrite, previous = true)?.let { Text(stringResource(it), feedback) }
}

@Composable
internal fun DiagnosticsPreview(
    view: DiagnosticExportDisplay, preview: () -> Unit, save: () -> Unit, hide: () -> Unit,
) {
    val payload = view.payload
    val latest = remember { mutableStateOf(view, referentialEqualityPolicy()) }
    SideEffect { latest.value = view }
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val trigger = rememberWfReviewTrigger(payload != null, view.notice != DiagnosticExportNotice.REPREVIEW)
    fun dispatch(intent: DiagnosticPreviewIntent) {
        if (latest.value !== view || !foreground.current(epoch) || !view.allows(intent)) return
        when (intent) {
            DiagnosticPreviewIntent.PREVIEW -> preview()
            DiagnosticPreviewIntent.SAVE -> save()
            DiagnosticPreviewIntent.CLOSE -> hide()
        }
    }

    WfContentCard {
        WfSectionTitle(R.string.wf_diagnostic_local_report)
        Text(stringResource(R.string.wf_diagnostic_contents))
        WfAction(R.string.wf_diagnostic_preview, enabled = payload == null, primary = false,
            focusRequester = trigger) { dispatch(DiagnosticPreviewIntent.PREVIEW) }
        if (payload == null) DiagnosticExportNotices(view)
    }
    if (payload != null && epoch != null) {
        val close: () -> Unit = { dispatch(DiagnosticPreviewIntent.CLOSE) }
        WfReviewSheet(
            title = R.string.wf_diagnostic_preview, close = close, fullPage = true, immediate = true,
            busy = view.waiting, actions = {
                WfAction(R.string.wf_diagnostic_save, view.allows(DiagnosticPreviewIntent.SAVE), busy = view.waiting) {
                    dispatch(DiagnosticPreviewIntent.SAVE)
                }
                WfAction(R.string.wf_diagnostic_hide, primary = false, onClick = wfReviewDismiss(close))
            },
        ) {
            Text(stringResource(R.string.wf_diagnostic_complete_preview))
            // Show exactly the already-redacted bytes the owner will write, with no UI-derived fields.
            Text(payload, fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.bodyMedium.copy(textDirection = TextDirection.Ltr))
            DiagnosticExportNotices(view)
        }
    }
}
