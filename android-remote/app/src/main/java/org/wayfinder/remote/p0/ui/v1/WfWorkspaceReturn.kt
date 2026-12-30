package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester

/** Lives only in the authorized composition. Never retain focus nodes or event contents in a route. */
internal class WfWorkspaceReturn(
    val target: WfDestination,
    val generation: Long,
    val positions: WfWorkspacePositions,
)

internal val LocalWorkspaceReturn = compositionLocalOf<WfWorkspaceReturn?> { null }

internal fun WfDestination.matchesOrigin(
    panel: WfPanel, revision: Long? = null, shortcut: WfHomeShortcut? = null,
): Boolean = this.panel == panel && this.revision == revision && this.shortcut == shortcut &&
    (panel != WfPanel.RECORD || revision != null) && (panel != WfPanel.ROOT || shortcut != null)

@Composable
internal fun wfOriginFocus(
    panel: WfPanel, revision: Long? = null, shortcut: WfHomeShortcut? = null, enabled: Boolean = true,
): FocusRequester? {
    val restore = LocalWorkspaceReturn.current ?: return null
    if (!enabled || !restore.target.matchesOrigin(panel, revision, shortcut)) return null
    val requester = remember(restore.generation) { FocusRequester() }
    LaunchedEffect(requester) {
        withFrameNanos { }
        restore.positions.requestOnce(restore.generation, requester)
    }
    return requester
}

internal fun Modifier.wfOrigin(requester: FocusRequester?): Modifier =
    if (requester == null) this else focusRequester(requester)
