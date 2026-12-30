package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import org.wayfinder.remote.p0.P3Kind
import org.wayfinder.remote.p0.P3Object
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.strictControlActions

@StringRes
internal fun wfPlanTitle(kind: P3Kind) = when (kind) {
    P3Kind.PROTECTED_EXIT -> R.string.wf_plan_protected
    P3Kind.SELECT_APPROVED_MEMBER -> R.string.wf_plan_member
    P3Kind.UPDATE_APPROVED_CHAIN -> R.string.wf_plan_chain
    P3Kind.TEST_CHAIN -> R.string.wf_plan_test
    P3Kind.EDIT_CHAIN -> R.string.wf_plan_edit
    P3Kind.REFRESH_FEED -> R.string.wf_plan_subscription
    P3Kind.REPLACE_CREDENTIAL -> R.string.wf_plan_credential
    P3Kind.STRICT_CHECK -> R.string.wf_plan_check
    P3Kind.STRICT_PAUSE -> R.string.wf_plan_pause
    P3Kind.STRICT_RESUME -> R.string.wf_plan_resume
}

@StringRes
private fun wfProtectedState(previous: String) = when (previous) {
    "active" -> R.string.wf_plan_active
    "paused" -> R.string.wf_plan_paused
    "ready" -> R.string.wf_plan_ready
    "blocked" -> R.string.wf_plan_blocked
    "guardOnly" -> R.string.wf_plan_guard_only
    else -> R.string.wf_plan_unknown
}

@StringRes
private fun wfFeedStep(old: String) = when (old) {
    "guardedFeed" -> R.string.wf_plan_guarded_feed
    "unconfigured_siteRoutes" -> R.string.wf_plan_add_sites
    "installed_siteRoutes" -> R.string.wf_plan_change_sites
    "unconfigured" -> R.string.wf_plan_add_feed
    "installed" -> R.string.wf_plan_change_feed
    else -> R.string.wf_plan_apply_feed
}

/** Only selection changes carry names. Opaque credential and feed references stay out of copy. */
internal fun wfPlanChange(
    row: P3Object, kind: P3Kind, name: (String) -> String, text: (Int, Array<out Any>) -> String,
): String {
    fun description(@StringRes id: Int, vararg args: Any) = text(id, args)
    return when {
        kind == P3Kind.REPLACE_CREDENTIAL || kind == P3Kind.REFRESH_FEED && row.old == "credential" ->
            description(R.string.wf_plan_secret_only)
        kind == P3Kind.STRICT_CHECK && row.old == "paused" && row.next == "check" ->
            description(R.string.wf_plan_check_paused)
        kind in strictControlActions -> description(
            R.string.wf_plan_strict_transition, description(wfProtectedState(row.old)),
            description(when (kind) {
                P3Kind.STRICT_CHECK -> R.string.wf_plan_action_check
                P3Kind.STRICT_PAUSE -> R.string.wf_plan_action_pause
                else -> R.string.wf_plan_action_resume
            }),
        )
        kind == P3Kind.REFRESH_FEED -> description(wfFeedStep(row.old))
        kind == P3Kind.TEST_CHAIN || kind == P3Kind.EDIT_CHAIN -> description(wfPlanTitle(kind))
        else -> description(when (kind) {
            P3Kind.SELECT_APPROVED_MEMBER -> R.string.wf_plan_select_member
            P3Kind.UPDATE_APPROVED_CHAIN -> R.string.wf_plan_change_chain
            else -> R.string.wf_plan_transition
        }, name(row.old), name(row.next))
    }
}
