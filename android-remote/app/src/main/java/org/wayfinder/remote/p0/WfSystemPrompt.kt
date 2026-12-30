package org.wayfinder.remote.p0

import androidx.annotation.StringRes

/** Display only. Each caller keeps its own authenticator and operation-specific proof. */
internal enum class WfSystemPrompt(@get:StringRes val title: Int, @get:StringRes val detail: Int) {
    UNLOCK(R.string.wf_diagnostic_unlock_title, R.string.wf_diagnostic_unlock_detail),
    MAINTENANCE(R.string.wf_diagnostic_maintenance_title, R.string.wf_diagnostic_maintenance_detail),
    FIXED_DIAGNOSTIC(R.string.wf_diagnostic_sign_title, R.string.wf_diagnostic_sign_detail),
}
