package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.ProductEvent
import org.wayfinder.remote.p0.R

@Composable
private fun WfRecordRow(event: ProductEvent, busy: Boolean, onOpenRecord: (Long) -> Unit) {
    val result = wfRecordResult(event.result)
    val palette = LocalWfV1Palette.current
    val openLabel = stringResource(R.string.wf_record_open)
    Column(
        modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp)
            .wfOrigin(wfOriginFocus(WfPanel.RECORD, event.revision, enabled = !busy))
            .clickable(enabled = !busy, role = Role.Button, onClickLabel = openLabel) {
                onOpenRecord(event.revision)
            }.padding(vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Text(stringResource(wfEventAction(event.action)), style = MaterialTheme.typography.titleMedium)
        Text(event.alias?.let(::wfIsolated) ?: stringResource(R.string.wf_record_unknown_object))
        Text(stringResource(result.label), color = if (result == WfRecordResult.UNKNOWN) palette.warn else palette.sub)
        Text(wfTime(event.at), color = palette.muted, style = MaterialTheme.typography.bodyMedium)
    }
    HorizontalDivider(color = palette.line)
}

/** Expanded state, scroll position and selection belong to the navigation host. */
@Composable
internal fun WfOperationHistory(
    snapshot: P2ReadSnapshot?, busy: Boolean, earlier: ((Long) -> Unit)?,
    compact: Boolean = false, expanded: Boolean = false, onExpandedChange: (Boolean) -> Unit = {},
    onOpenRecord: (Long) -> Unit = {},
) {
    WfSectionTitle(if (compact) R.string.wf_v1_events else R.string.wf_settings_history)
    val events = wfOperationEvents(snapshot)
    if (events == null) {
        Text(stringResource(R.string.wf_record_unavailable))
        return
    }
    if (events.isEmpty()) {
        Text(stringResource(R.string.wf_v1_events_absent))
        return
    }
    val collapsedSize = wfHistoryCollapsedSize(compact)
    val shown = if (expanded) events else events.take(collapsedSize)
    val formatter = DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM)
        .withLocale(LocalConfiguration.current.locales[0])
    for ((day, group) in wfRecordDays(shown, ZoneId.systemDefault())) {
        Text(formatter.format(day), modifier = Modifier.semantics { heading() },
            style = MaterialTheme.typography.titleMedium)
        for (event in group) key(event.revision) { WfRecordRow(event, busy, onOpenRecord) }
    }
    if (events.size > collapsedSize) {
        WfAction(if (expanded) R.string.wf_record_expanded else R.string.wf_record_expand,
            enabled = !busy, primary = false) { onExpandedChange(!expanded) }
    }
    if (compact || earlier == null || snapshot?.details?.nextBefore == null) return
    val cursor = wfEarlierCursor(snapshot, events)
    when {
        events.size >= WF_HISTORY_LIMIT -> Text(stringResource(R.string.wf_record_limit))
        cursor == null -> Text(stringResource(R.string.wf_record_unavailable))
        else -> WfAction(R.string.wf_record_more, enabled = !busy, primary = false) {
            onExpandedChange(true)
            earlier(cursor)
        }
    }
}

@Composable
internal fun WfOperationRecord(snapshot: P2ReadSnapshot?, revision: Long, onBack: () -> Unit) {
    val event = wfRecordByRevision(snapshot, revision)
    WfContentCard {
        if (event == null) {
            Text(stringResource(R.string.wf_record_absent),
                modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        } else {
            val result = wfRecordResult(event.result)
            WfFieldValue(R.string.wf_record_title_action, stringResource(wfEventAction(event.action)))
            WfFieldValue(R.string.wf_record_object,
                event.alias?.let(::wfIsolated) ?: stringResource(R.string.wf_record_unknown_object))
            WfFieldValue(R.string.wf_record_time, wfTime(event.at))
            WfFieldValue(R.string.wf_record_status, stringResource(result.label))
            WfFieldValue(R.string.wf_record_id,
                event.operationId?.let(::wfIsolated) ?: stringResource(R.string.wf_record_missing), mono = true)
            WfFieldValue(R.string.wf_record_number, wfWholeNumber(event.revision))
            WfFieldValue(R.string.wf_record_next, stringResource(result.next))
        }
        WfAction(R.string.wf_v1_back, primary = false, onClick = onBack)
    }
}
