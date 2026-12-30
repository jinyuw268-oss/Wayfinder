package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.dp
import org.wayfinder.remote.p0.FeedFailure
import org.wayfinder.remote.p0.FeedHistoryResult
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R

@Composable
internal fun WfFeedQuota(row: P2Row) {
    val used = row.details.usedBytes
    val total = row.details.totalBytes
    val fraction = wfQuotaFraction(used, total)
    val palette = LocalWfV1Palette.current
    val over = fraction != null && used != null && total != null && used > total
    val usage = when {
        used != null && total != null -> stringResource(R.string.wf_feed_usage, wfTransferSize(used), wfTransferSize(total))
        used != null -> stringResource(R.string.wf_feed_used_only, wfTransferSize(used))
        total != null -> stringResource(R.string.wf_feed_limit_only, wfTransferSize(total))
        else -> stringResource(R.string.wf_feed_usage_missing)
    }
    Text(usage, style = MaterialTheme.typography.bodyMedium)
    if (fraction != null) {
        val label = stringResource(R.string.wf_feed_usage_accessible, wfIsolated(row.alias), usage)
        LinearProgressIndicator(
            progress = { fraction },
            modifier = Modifier.fillMaxWidth().semantics { stateDescription = label },
            color = if (over) palette.warn else palette.brand,
            trackColor = palette.line,
        )
    }
    if (over) Text(stringResource(R.string.wf_feed_over), color = palette.warn)
}

@Composable
internal fun WfFeedDetails(row: P2Row, modifier: Modifier = Modifier) {
    val details = row.details
    val missing = stringResource(R.string.wf_feed_missing)
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(stringResource(R.string.wf_feed_available, row.count?.let { wfWholeNumber(it) } ?: missing))
        WfFeedQuota(row)
        WfFieldValue(R.string.wf_feed_expires, details.expiresAt?.let { wfTime(it) } ?: missing)
        WfFieldValue(R.string.wf_feed_success, details.lastSuccess?.let { wfTime(it) } ?: missing)
        if (row.state == "error" || row.state == "unavailable") {
            Text(stringResource(R.string.wf_feed_source_offline), color = LocalWfV1Palette.current.warn)
        }
        details.references?.let { Text(stringResource(R.string.wf_feed_references, wfWholeNumber(it))) }
        WfSectionTitle(R.string.wf_feed_history)
        val entries = details.refreshHistory
        if (entries.isNullOrEmpty()) Text(stringResource(R.string.wf_feed_history_missing))
        else for (entry in entries) {
            val label = when (entry.result) {
                FeedHistoryResult.STAGED -> stringResource(R.string.wf_feed_staged)
                FeedHistoryResult.PUBLISHED -> stringResource(R.string.wf_feed_saved)
                FeedHistoryResult.KEPT_PREVIOUS -> stringResource(
                    R.string.wf_feed_retained, stringResource(wfFeedFailureLabel(entry.reason)),
                )
            }
            Text(stringResource(R.string.wf_feed_history_row, wfTime(entry.at), label),
                style = MaterialTheme.typography.bodyMedium)
        }
    }
}

internal fun wfFeedFailureLabel(reason: FeedFailure?): Int = when (reason) {
    FeedFailure.UNAVAILABLE -> R.string.wf_feed_retry_later
    FeedFailure.INVALID_CANDIDATE -> R.string.wf_feed_review_source
    FeedFailure.CONFLICT -> R.string.wf_feed_recheck_version
    FeedFailure.STORAGE -> R.string.wf_feed_local_storage
    null -> R.string.wf_feed_unknown_failure
}
