package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.BuildConfig
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.allowsInvites

internal enum class WfNoticeId(val asset: String, @get:StringRes val title: Int) {
    COMPONENTS("components", R.string.wf_workspace_components),
    NATIVE("native", R.string.wf_workspace_native),
    GPL("gpl", R.string.wf_workspace_gpl),
    APACHE("apache", R.string.wf_workspace_apache),
}

internal class WfNoticeContent(
    val selected: WfNoticeId? = null,
    val loading: Boolean = false,
    val paragraphs: List<String> = emptyList(),
)

@Composable
internal fun WfAbout(
    available: Set<P2Capability>, snapshot: P2ReadSnapshot?, disconnected: Boolean,
    notices: WfNoticeContent, openNotice: (WfNoticeId?) -> Unit,
) {
    Text(stringResource(R.string.wf_workspace_version, BuildConfig.VERSION_NAME, wfWholeNumber(BuildConfig.VERSION_CODE)))
    Text(wfIsolated(BuildConfig.APPLICATION_ID))
    Text(stringResource(R.string.wf_workspace_supports))
    Text(if (snapshot == null) stringResource(R.string.wf_workspace_protocol_pending)
        else stringResource(R.string.wf_workspace_protocol, wfWholeNumber(snapshot.protocolMinor)))
    if (disconnected) Text(stringResource(R.string.wf_workspace_unverified))
    else {
        val grants = snapshot?.productGrants
        val entries = listOf(R.string.wf_workspace_cap_read to (P2Capability.OVERVIEW in available),
            R.string.wf_workspace_cap_policy to (P2Capability.POLICY in available),
            R.string.wf_workspace_cap_watch to (P2Capability.EVENTS in available), R.string.wf_workspace_cap_details to grants?.snapshotDetails,
            R.string.wf_workspace_cap_strict to grants?.strictWrite, R.string.wf_workspace_cap_feed to grants?.feed,
            R.string.wf_workspace_cap_credential to grants?.credential, R.string.wf_workspace_cap_revoke to grants?.actions?.contains("device.revoke"),
            R.string.wf_workspace_cap_invite to grants?.allowsInvites(),
            R.string.wf_workspace_cap_token to grants?.actions?.contains("subscription.stageCredential"),
            R.string.wf_workspace_cap_switch to grants?.actions?.contains("proxy.select"),
            R.string.wf_workspace_cap_update to grants?.actions?.contains("chain.update"),
            R.string.wf_workspace_cap_test to grants?.actions?.contains("chain.test"),
            R.string.wf_workspace_cap_edit to grants?.actions?.contains("chain.edit"),
            R.string.wf_workspace_cap_check to grants?.actions?.contains("strict.check"),
            R.string.wf_workspace_cap_pause to grants?.actions?.contains("strict.pause"),
            R.string.wf_workspace_cap_resume to grants?.actions?.contains("strict.resume"))
        for ((item, active) in entries) {
            val state = when (active) {
                true -> R.string.wf_workspace_announced
                false -> R.string.wf_workspace_not_offered
                null -> R.string.wf_workspace_check_home
            }
            Text(stringResource(R.string.wf_health_status_line, stringResource(item), stringResource(state)))
        }
    }
    Text(stringResource(R.string.wf_workspace_license))
    for (id in WfNoticeId.entries) {
        val label = stringResource(id.title)
        val showing = notices.selected == id
        WfAction(if (showing) stringResource(R.string.wf_workspace_collapse, label) else label, primary = false) {
            openNotice(id.takeUnless { showing })
        }
        if (showing) when {
            notices.loading -> Text(stringResource(R.string.wf_workspace_loading))
            notices.paragraphs.isEmpty() -> Text(stringResource(R.string.wf_workspace_unavailable))
            else -> notices.paragraphs.forEach { Text(it, style = MaterialTheme.typography.bodySmall) }
        }
    }
}
