package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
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

internal class WfPhoneListRead(
    val allowed: Boolean, val waiting: Boolean, val loading: Boolean, val refresh: () -> Unit,
)

/** Owned by the navigation entry, not the scrollable content. A failure never starts a retry loop. */
@Composable
internal fun rememberWfPhoneListRead(
    generation: Long, visible: Boolean, allowed: Boolean, busy: Boolean, read: () -> Unit,
): WfPhoneListRead {
    var requested by remember(generation, visible) { mutableStateOf(false) }
    var refreshing by remember(generation, visible) { mutableStateOf(false) }
    val pending = visible && allowed && !requested
    val refresh = {
        if (visible && allowed && !busy) {
            requested = true
            refreshing = true
            read()
        }
    }
    LaunchedEffect(generation, pending, busy, refreshing) {
        if (pending && !busy) refresh()
        else if (!busy) refreshing = false
    }
    return WfPhoneListRead(allowed, busy, pending || refreshing, refresh)
}

@Composable
internal fun WfAccountSection(
    summary: P2ReadSnapshot?, list: WfPhoneListRead,
    phoneActions: (@Composable (P2ReadSnapshot) -> Unit)?,
) {
    val overview = wfAccountOverview(summary)
    WfContentCard {
        WfSectionTitle(R.string.wf_v1_account)
        Text(stringResource(R.string.wf_v1_scopes))
        when {
            list.loading -> Text(stringResource(R.string.wf_settings_updating))
            !list.allowed -> Text(stringResource(R.string.wf_settings_refresh_locked))
            overview != null && phoneActions != null -> phoneActions(overview)
            else -> Text(stringResource(R.string.wf_settings_refresh_reason))
        }
        if (list.allowed && !list.loading) {
            WfAction(R.string.wf_settings_refresh_phones, primary = false, busy = list.waiting, onClick = list.refresh)
        }
    }
    WfContentCard {
        WfSectionTitle(R.string.wf_settings_replacement)
        Text(stringResource(R.string.wf_settings_old_available))
        Text(stringResource(R.string.wf_settings_old_missing))
        Text(stringResource(R.string.wf_settings_local_pair))
        Text(stringResource(R.string.wf_settings_remote_recovery))
    }
}
