package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.rememberWfReviewTrigger
import org.wayfinder.remote.p0.ui.v1.wfAliasMatches
import org.wayfinder.remote.p0.ui.v1.wfOrdinalLabel
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.wfRowLabel

internal const val PRODUCT_SEARCH_AFTER = 8

/** Closing is always passive. A deliberate choice can only request a preview. */
@Composable
internal fun ProductChoiceSheet(
    scope: ProductObjectScope, @StringRes title: Int, @StringRes triggerLabel: Int,
    fullPage: Boolean, preview: (P3Request) -> Unit,
    content: @Composable ((P3Request) -> Unit) -> Unit,
) {
    var open by remember(scope.blocked) { mutableStateOf(false) }
    val trigger = rememberWfReviewTrigger(open, !scope.blocked)
    WfAction(triggerLabel, enabled = !scope.blocked, primary = false,
        busy = scope.busy, focusRequester = trigger) { open = true }
    if (open) {
        val close: () -> Unit = { open = false }
        WfReviewSheet(title, close, fullPage = fullPage, actions = {
            WfAction(R.string.wf_route_close, primary = false, onClick = wfReviewDismiss(close))
        }) {
            WfFieldValue(R.string.wf_object_target, wfRowLabel(scope.packet, scope.row))
            content { request ->
                if (open && !scope.blocked) {
                    close()
                    preview(request)
                }
            }
        }
    }
}

@Composable
private fun ProductMemberRows(
    scope: ProductObjectScope, kind: P3Kind, names: List<Pair<String, String>>,
    search: Boolean, preview: (P3Request) -> Unit,
) {
    var query by remember { mutableStateOf("") }
    if (search) {
        OutlinedTextField(
            value = query, onValueChange = { if (it.length <= 48) query = it },
            singleLine = true, modifier = Modifier.fillMaxWidth(),
            label = { Text(stringResource(R.string.wf_object_find_member)) },
        )
        if (query.isNotEmpty()) WfAction(R.string.wf_route_search_reset, primary = false) { query = "" }
    }
    val shown = productMemberRows(scope.row.details.members, query)
    if (shown.isEmpty()) Text(stringResource(R.string.wf_route_search_empty))
    for (member in shown) key(member.id) {
        val label = wfOrdinalLabel(names, member.id, member.label)
        when {
            member.selected -> WfFieldValue(R.string.wf_object_current, label)
            kind !in scope.permitted -> Text(label)
            else -> {
                val request = scope.request(kind, member.id)
                val action = if (kind == P3Kind.SELECT_APPROVED_MEMBER) R.string.wf_object_preview_member
                    else R.string.wf_object_preview_chain
                WfAction(
                    stringResource(action, label), enabled = !scope.blocked && request != null,
                    primary = false, busy = scope.busy,
                    disabledReason = if (request == null) stringResource(R.string.wf_object_refresh_required) else null,
                ) { if (wfAliasMatches(member.label, query)) request?.let(preview) }
            }
        }
    }
}

@Composable
internal fun ProductMemberControls(scope: ProductObjectScope, preview: (P3Request) -> Unit) {
    val group = scope.row.details.kind == "group"
    val kind = if (group) P3Kind.SELECT_APPROVED_MEMBER else P3Kind.UPDATE_APPROVED_CHAIN
    val title = if (group) R.string.wf_object_approved_group else R.string.wf_object_approved_chain
    val members = scope.row.details.members
    val names = members.map { it.id to it.label }
    WfContentCard {
        WfSectionTitle(title)
        if (!group) Text(stringResource(R.string.wf_object_entire_chain))
        when {
            members.isEmpty() -> Text(stringResource(R.string.wf_object_no_members))
            members.size > PRODUCT_SEARCH_AFTER -> {
                members.singleOrNull { it.selected }?.let {
                    WfFieldValue(R.string.wf_object_current, wfOrdinalLabel(names, it.id, it.label))
                }
                ProductChoiceSheet(scope, title, R.string.wf_object_open_members, true, preview) { choose ->
                    ProductMemberRows(scope, kind, names, search = true, preview = choose)
                }
            }
            else -> ProductMemberRows(scope, kind, names, search = false, preview = preview)
        }
        if (kind !in scope.permitted) Text(stringResource(R.string.wf_object_no_selection))
    }
}
