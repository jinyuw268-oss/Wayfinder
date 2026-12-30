package org.wayfinder.remote.p0.ui.v1

import androidx.annotation.StringRes
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.RecoveryAuthorityProjection
import org.wayfinder.remote.p0.RecoveryScope

@Composable
internal fun WfNavigation(value: WfPage, select: (WfPage) -> Unit, layout: WfV1Layout) {
    if (layout.rail) {
        Column(Modifier.width(WfV1Size.rail).fillMaxHeight().background(LocalWfV1Palette.current.surface)
            .verticalScroll(rememberScrollState()).selectableGroup()) {
            WfPage.entries.forEach { WfTab(it, value == it, { select(it) }, Modifier.fillMaxWidth(), layout.showNavIcons) }
        }
    } else {
        WfV1BottomTabs(layout, value.ordinal) { index, modifier ->
            val page = WfPage.entries[index]
            WfTab(page, value == page, { select(page) }, modifier, layout.showNavIcons)
        }
    }
}

@Composable
private fun WfTab(page: WfPage, selected: Boolean, onClick: () -> Unit, modifier: Modifier, showIcon: Boolean) {
    val p = LocalWfV1Palette.current
    val color = if (selected) p.brandText else p.muted
    val capsule = animateColorAsState(if (selected) p.tint else Color.Transparent,
        animationSpec = LocalWfV1Motion.current.spec(WfV1Transition.TAB), label = "tab selection")
    Column(modifier.heightIn(min = if (showIcon) WfV1Size.nav else WfV1Size.appBar).selectable(selected, role = Role.Tab, onClick = onClick)
        .padding(horizontal = 2.dp, vertical = WfV1Space.iconGap),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
        if (showIcon) Box(Modifier.widthIn(max = 54.dp).fillMaxWidth().height(30.dp)
            .background(capsule.value, WfV1Radius.pillShape),
            contentAlignment = Alignment.Center) { WfV1Icon(wfV1NavigationIcon(page), color, null, size = WfV1Size.navigationIcon) }
        Text(
            stringResource(page.title), color = color, textAlign = TextAlign.Center,
            style = MaterialTheme.typography.labelMedium,
            fontWeight = if (selected) FontWeight.Bold else FontWeight.Medium,
            modifier = if (!showIcon) Modifier.background(capsule.value, RoundedCornerShape(WfV1Radius.control))
                .padding(horizontal = WfV1Space.iconGap, vertical = 2.dp) else Modifier,
        )
    }
}

@Composable
internal fun WfHeader(@StringRes title: Int, showCompass: Boolean, back: (() -> Unit)?, layout: WfV1Layout, titleFocus: FocusRequester) {
    val modifier = Modifier.fillMaxWidth().heightIn(min = WfV1Size.appBar).padding(horizontal = layout.gutterDp.dp, vertical = WfV1Space.iconGap)
    val backButton: @Composable () -> Unit = {
        if (back != null) OutlinedButton(back, Modifier.heightIn(min = WfV1Size.minTap)) { Text(stringResource(R.string.wf_v1_back)) }
    }
    val heading: @Composable (Modifier) -> Unit = { textModifier ->
        Text(stringResource(title), textModifier.focusRequester(titleFocus).focusable().semantics { heading() }, style = MaterialTheme.typography.headlineMedium)
    }
    if (back != null && layout.stackHeader) {
        Column(modifier, verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
            backButton()
            heading(Modifier.fillMaxWidth())
        }
    } else {
        Row(modifier, horizontalArrangement = Arrangement.spacedBy(WfV1Space.actionGap), verticalAlignment = Alignment.CenterVertically) {
            backButton()
            if (showCompass) WfV1Compass()
            heading(Modifier.weight(1f))
        }
    }
}

@Composable
internal fun WfNotice(recentAt: Instant?, gutter: androidx.compose.ui.unit.Dp, offline: Boolean) {
    val p = LocalWfV1Palette.current
    Column(Modifier.fillMaxWidth().background(p.warnBg)
        .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }
        .padding(horizontal = gutter, vertical = WfV1Space.actionGap),
        verticalArrangement = Arrangement.spacedBy(WfV1Space.iconGap)) {
        Text(stringResource(if (offline) R.string.wf_v1_offline else R.string.wf_health_rechecking),
            Modifier.semantics { heading() },
            color = p.warn, style = MaterialTheme.typography.titleMedium)
        Text(stringResource(if (offline) R.string.wf_v1_offline_explain else R.string.wf_health_recheck_explain), color = p.warn)
        Text(stringResource(R.string.wf_health_status_line, stringResource(R.string.wf_v1_last_sync),
            recentAt?.let { wfTime(it) } ?: stringResource(R.string.wf_v1_unknown)), color = p.warn)
        if (recentAt != null) Text(stringResource(R.string.wf_v1_stale), color = p.warn)
    }
}

@Composable
internal fun WfHero(@StringRes title: Int, @StringRes subtitle: Int, detail: String? = null,
    stale: Boolean = false, compass: Boolean = false, onClick: (() -> Unit)? = null) {
    val p = LocalWfV1Palette.current
    val shape = RoundedCornerShape(WfV1Radius.hero)
    val brush = Brush.horizontalGradient(if (stale) listOf(p.neutralBg, p.neutralBg) else listOf(p.heroA,p.heroB))
    val ink = if (stale) p.neutral else p.heroInk
    val base = Modifier.fillMaxWidth().background(brush, shape)
        .wfOrigin(wfOriginFocus(WfPanel.DIAGNOSIS, enabled = onClick != null))
    Column((if (onClick == null) base else base.clickable(role = Role.Button,onClick = onClick)).padding(WfV1Space.heroInset),
        verticalArrangement = Arrangement.spacedBy(WfV1Space.actionGap)) {
        if (compass) WfV1Compass(WfV1Size.minTap)
        Text(stringResource(title), Modifier.semantics { heading() }, color = ink,
            style = MaterialTheme.typography.headlineLarge)
        Text(stringResource(subtitle), color = ink, style = MaterialTheme.typography.bodyMedium)
        detail?.let { Text(it,color = ink,style = MaterialTheme.typography.titleMedium) }
    }
}

@Composable
internal fun WfFullColumn(content: @Composable ColumnScope.() -> Unit) {
    val p = LocalWfV1Palette.current
    Surface(Modifier.fillMaxSize(), color = p.background) {
        val window = rememberWfV1Window()
        Box(Modifier.fillMaxSize().wfV1SafeDrawing(window), contentAlignment = Alignment.TopCenter) {
            Column(Modifier.widthIn(max = WfV1Size.maxColumn).fillMaxWidth().verticalScroll(rememberScrollState()).padding(WfV1Space.cardInset),
                verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap), content = content)
        }
    }
}

@Composable
internal fun WfButton(@StringRes label: Int, click: () -> Unit, primary: Boolean = true, enabled: Boolean = true) =
    WfAction(label, enabled = enabled, primary = primary, onClick = click)

@Composable
internal fun wfTime(instant: Instant?): String {
    if (instant == null) return stringResource(R.string.wf_v1_never)
    val zone = ZoneId.systemDefault()
    return stringResource(R.string.wf_workspace_timestamp,
        DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT).withZone(zone).format(instant), wfIsolated(zone.id))
}


@Composable
internal fun WfRecoveryAuthorityNotice(notice: RecoveryAuthorityProjection, close: () -> Unit) {
    WfContentCard {
        Text(stringResource(R.string.wf_recovery_check_ok),
            Modifier.semantics { liveRegion = LiveRegionMode.Polite; heading() },
            style = MaterialTheme.typography.titleMedium)
        Text(stringResource(R.string.wf_recovery_scope_title))
        if (notice.scope.isEmpty()) Text(stringResource(R.string.wf_recovery_empty_scope))
        else for (item in notice.scope) Text(stringResource(when (item) {
            RecoveryScope.SNAPSHOT -> R.string.wf_recovery_scope_snapshot
            RecoveryScope.OVERVIEW -> R.string.wf_recovery_scope_overview
            RecoveryScope.HEALTH -> R.string.wf_recovery_scope_health
            RecoveryScope.POLICY -> R.string.wf_v1_read_policy
            RecoveryScope.NODES -> R.string.wf_recovery_scope_nodes
            RecoveryScope.TERMINALS -> R.string.wf_recovery_scope_terminals
            RecoveryScope.SUBSCRIPTIONS -> R.string.wf_recovery_scope_subscriptions
            RecoveryScope.EVENTS -> R.string.wf_recovery_scope_events
            RecoveryScope.MAINTENANCE -> R.string.wf_recovery_scope_maintenance
            RecoveryScope.REFRESH_SUBSCRIPTIONS -> R.string.wf_recovery_scope_feed
            RecoveryScope.STAGE_CREDENTIAL -> R.string.wf_recovery_scope_credential
            RecoveryScope.PREVIEW_EXIT -> R.string.wf_recovery_scope_preview
            RecoveryScope.EXIT_CHOICES -> R.string.wf_recovery_scope_choices
            RecoveryScope.APPROVED_EXIT_WRITE -> R.string.wf_recovery_scope_write
            RecoveryScope.FIXED_DIAGNOSTIC -> R.string.wf_recovery_scope_diagnostic
        }))
        WfAction(R.string.wf_recovery_close_notice, primary = false, onClick = close)
    }
}
