package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.R

internal fun wfAccountOverview(summary: P2ReadSnapshot?): P2ReadSnapshot? =
    summary?.takeIf { it.action == P2Capability.OVERVIEW && it.productGrants.snapshotDetails }

internal fun wfSettingsRoleLabel(role: String?): Int = when (role) {
    "viewer" -> R.string.wf_settings_viewer
    "maintainer" -> R.string.wf_settings_maintainer
    "administrator" -> R.string.wf_settings_admin
    else -> R.string.wf_settings_pending
}

/** The host owns navigation, current authorization and session commands. */
@Composable
internal fun WfSettingsSection(
    summary: P2ReadSnapshot?,
    onOpenPhones: () -> Unit, onOpenHistory: () -> Unit, onDiagnose: () -> Unit, onOpenAbout: () -> Unit,
    appearance: @Composable () -> Unit, session: @Composable () -> Unit,
) {
    val overview = wfAccountOverview(summary)
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_account)
        WfFieldValue(R.string.wf_settings_role, stringResource(wfSettingsRoleLabel(overview?.details?.role)))
        WfAction(R.string.wf_settings_phones, primary = false,
            focusRequester = wfOriginFocus(WfPanel.PHONES), onClick = onOpenPhones)
    }
    WfContentCard {
        WfSectionTitle(R.string.wf_settings_support)
        WfAction(R.string.wf_v1_diagnose, primary = false,
            focusRequester = wfOriginFocus(WfPanel.DIAGNOSIS), onClick = onDiagnose)
        WfAction(R.string.wf_settings_history, primary = false,
            focusRequester = wfOriginFocus(WfPanel.HISTORY), onClick = onOpenHistory)
        WfAction(R.string.wf_settings_about, primary = false,
            focusRequester = wfOriginFocus(WfPanel.ABOUT), onClick = onOpenAbout)
    }
    appearance()
    WfContentCard {
        WfSectionTitle(R.string.wf_settings_session)
        Text(stringResource(R.string.wf_settings_sign_out_hint))
        session()
    }
}

@Composable
internal fun WfAccountSection(
    summary: P2ReadSnapshot?, canRefresh: Boolean, busy: Boolean, onRefresh: () -> Unit,
    phoneActions: (@Composable (P2ReadSnapshot) -> Unit)?,
) {
    val overview = wfAccountOverview(summary)
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_account)
        Text(stringResource(R.string.wf_v1_scopes))
        if (overview != null && phoneActions != null) phoneActions(overview)
        else Text(stringResource(R.string.wf_settings_refresh_reason))
        WfAction(R.string.wf_v1_device_check, primary = false, busy = busy, enabled = canRefresh,
            disabledReason = if (!canRefresh) stringResource(R.string.wf_settings_refresh_locked) else null,
            onClick = onRefresh)
    }
    WfContentCard {
        WfSectionTitle(R.string.wf_settings_replacement)
        Text(stringResource(R.string.wf_settings_old_available))
        Text(stringResource(R.string.wf_settings_old_missing))
        Text(stringResource(R.string.wf_settings_local_pair))
        Text(stringResource(R.string.wf_settings_remote_recovery))
    }
}
