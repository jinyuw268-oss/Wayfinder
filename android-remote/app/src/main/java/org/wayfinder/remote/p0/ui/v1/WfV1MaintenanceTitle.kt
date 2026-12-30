package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import org.wayfinder.remote.p0.P3Kind
import org.wayfinder.remote.p0.R

@StringRes
internal fun wfV1MaintenanceTitle(kind: P3Kind): Int = when (kind) {
    P3Kind.PROTECTED_EXIT -> R.string.wf_maintenance_title_protected_exit
    P3Kind.SELECT_APPROVED_MEMBER -> R.string.wf_maintenance_title_select_approved_member
    P3Kind.UPDATE_APPROVED_CHAIN -> R.string.wf_maintenance_title_update_approved_chain
    P3Kind.TEST_CHAIN -> R.string.wf_maintenance_title_test_chain
    P3Kind.EDIT_CHAIN -> R.string.wf_maintenance_title_edit_chain
    P3Kind.REFRESH_FEED -> R.string.wf_maintenance_title_refresh_feed
    P3Kind.REPLACE_CREDENTIAL -> R.string.wf_maintenance_title_replace_credential
    P3Kind.STRICT_CHECK -> R.string.wf_maintenance_title_strict_check
    P3Kind.STRICT_PAUSE -> R.string.wf_maintenance_title_strict_pause
    P3Kind.STRICT_RESUME -> R.string.wf_maintenance_title_strict_resume
}
