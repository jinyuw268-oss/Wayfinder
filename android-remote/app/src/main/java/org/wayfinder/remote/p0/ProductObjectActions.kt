package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfContentCard
import org.wayfinder.remote.p0.ui.v1.WfV1Space
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground

internal val strictControlActions = setOf(P3Kind.STRICT_CHECK,P3Kind.STRICT_PAUSE,P3Kind.STRICT_RESUME)
internal val settledProductPhases = setOf("confirmed","rolledBack","expired","conflict","needsLocal")
internal const val PRODUCT_FEED_SECRET = "subscription.stageCredential"
internal fun canReplaceFeedSecret(grants:ProductGrants,packet:P2ReadSnapshot,row:P2Row):Boolean =
    packet.action==P2Capability.SUBSCRIPTIONS && packet.rows.singleOrNull { it.id==row.id }===row &&
        row.allowsProductAction(P3Kind.REFRESH_FEED) && PRODUCT_FEED_SECRET in row.details.actions &&
        listOf(grants,packet.productGrants).all {
            productAllowsMutation(it,P3Kind.REFRESH_FEED) && PRODUCT_FEED_SECRET in it.actions
        }

/** Presentation only. A new signed session and the server-side trial still decide the outcome. */
internal data class ProductPausedCheck(
    val target: String, val revision: Long, val alias: String, val hops: List<String>,
) {
    fun matches(rows: List<P3Object>): Boolean {
        val row = rows.singleOrNull() ?: return false
        return row.id == target && row.revision == revision && row.guarded &&
            row.old == "paused" && row.next == "check" && row.hops in 1..2 && row.hops == hops.size
    }
}

internal fun pausedCheckScope(packet: P2ReadSnapshot, target: String): ProductPausedCheck? {
    if (packet.action != P2Capability.STRICT || packet.revision <= 0 ||
        !productAllowsMutation(packet.productGrants, P3Kind.STRICT_CHECK)) return null
    val row = packet.rows.singleOrNull { it.id == target } ?: return null
    if (row.state != "paused" || !packet.protectedTerminal(row, packet.at) ||
        !row.allowsProductAction(P3Kind.STRICT_CHECK) || row.details.failedHop != null) return null
    val required = when (row.details.kind) {
        "node" -> 1
        "chain" -> 2
        else -> return null
    }
    if (row.details.hops.size != required || row.details.hops.any { it.isBlank() }) return null
    return ProductPausedCheck(target, packet.revision, row.alias, row.details.hops.toList())
}

internal data class ProductTrialRead(
    val alias:String, val revision:Long, val at:Instant, val pausedCheck: ProductPausedCheck? = null,
    val chain: ProductChainReview? = null, val guardedAt: Instant? = null,
) {
    fun protectionCurrent(kind: P3Kind, now: Instant): Boolean =
        kind !in strictControlActions || productObservationFresh(guardedAt, at, now)
}
internal fun checkedTrialRead(
    read:P2ReadSnapshot, action:P2Capability, target:String, kind:P3Kind, outcome:P3Outcome,
    ref:P3Reference, now:Instant, pausedCheck: ProductPausedCheck? = null,
    chain: ProductChainReview? = null,
):ProductTrialRead? {
    if (read.action!=action || read.revision<=0 || outcome.phase!="awaitingConfirmation" ||
        outcome.id!=ref.id || outcome.confirmBy?.isAfter(now)!=true || read.at.isBefore(outcome.serverAt) ||
        !productAllowsMutation(read.productGrants,kind)) return null
    val row=read.rows.singleOrNull { it.id==target } ?: return null
    if (!row.allowsProductAction(kind)) return null
    if (action == P2Capability.STRICT && (!read.protectedTerminal(row, now) ||
        row.details.kind !in setOf("node", "chain"))) return null
    if (pausedCheck != null) {
        if (kind != P3Kind.STRICT_CHECK || pausedCheckScope(read, target) != pausedCheck) return null
    } else if (kind == P3Kind.STRICT_CHECK && row.state == "paused") return null
    if (kind in inPlaceChainActions) {
        if (chain == null || chain.kind != kind || chain.target != target || !chain.matches(read)) return null
    } else if (chain != null) return null
    return ProductTrialRead(row.alias, read.revision, read.at, pausedCheck, chain,
        guardedAt = row.lastChecked.takeIf { action == P2Capability.STRICT })
}

internal fun productAllowsMutation(grants:ProductGrants, kind:P3Kind):Boolean =
    grants.snapshotDetails && grants.maintenance && when (kind) {
        P3Kind.REFRESH_FEED -> grants.feed
        P3Kind.REPLACE_CREDENTIAL -> grants.credential
        P3Kind.PROTECTED_EXIT -> false // Assigned exits must use the dedicated strict trial path.
        else -> kind.wire in grants.actions
    }

internal fun P2Row.allowsProductAction(kind:P3Kind):Boolean = when(kind) {
    P3Kind.REFRESH_FEED -> P3_FEED_CAP in details.actions
    P3Kind.REPLACE_CREDENTIAL -> P4_CREDENTIAL_CAP in details.actions || "credential.stage" in details.actions
    P3Kind.PROTECTED_EXIT -> false
    else -> kind.wire in details.actions
}

/** Busy state and missing health evidence can disable a permitted action. They never grant one. */
internal fun visibleProductActions(grants: ProductGrants, packet: P2ReadSnapshot, row: P2Row): Set<P3Kind> {
    if (packet.rows.singleOrNull { it.id == row.id } !== row) return emptySet()
    val kinds = when (packet.action) {
        P2Capability.STRICT -> if (row.details.kind in setOf("node", "chain")) setOf(
            P3Kind.STRICT_CHECK, if (row.state == "paused") P3Kind.STRICT_RESUME else P3Kind.STRICT_PAUSE,
        ) else emptySet()
        P2Capability.PROXIES -> when (row.details.kind) {
            "group" -> setOf(P3Kind.SELECT_APPROVED_MEMBER)
            "chain" -> setOf(P3Kind.UPDATE_APPROVED_CHAIN, P3Kind.TEST_CHAIN, P3Kind.EDIT_CHAIN, P3Kind.REPLACE_CREDENTIAL)
            "residential" -> setOf(P3Kind.REPLACE_CREDENTIAL)
            else -> emptySet()
        }
        P2Capability.SUBSCRIPTIONS -> setOf(P3Kind.REFRESH_FEED)
        else -> emptySet()
    }
    return kinds.filterTo(linkedSetOf()) {
        productAllowsMutation(grants, it) && productAllowsMutation(packet.productGrants, it) && row.allowsProductAction(it)
    }
}

internal fun productObjectPreview(snapshot:P2ReadSnapshot, row:P2Row, kind:P3Kind, candidate:String):P3Request? {
    if (!productAllowsMutation(snapshot.productGrants,kind) || snapshot.rows.singleOrNull { it.id==row.id } !== row ||
        !row.allowsProductAction(kind) || !privateObjectId.matches(candidate) || snapshot.revision<=0) return null
    val keepPaused = if (kind == P3Kind.STRICT_CHECK && row.state == "paused")
        pausedCheckScope(snapshot, row.id) ?: return null else null
    val allowed = when(kind) {
        P3Kind.SELECT_APPROVED_MEMBER, P3Kind.UPDATE_APPROVED_CHAIN ->
            snapshot.action==P2Capability.PROXIES &&
                row.details.kind==(if (kind==P3Kind.SELECT_APPROVED_MEMBER) "group" else "chain") &&
                row.details.members.singleOrNull { it.id==candidate }?.selected==false
        P3Kind.TEST_CHAIN, P3Kind.EDIT_CHAIN ->
            snapshot.action == P2Capability.PROXIES && row.details.kind == "chain" &&
                candidate != row.id && row.details.hops.size == 2 && row.details.hops.none { it.isBlank() } &&
                if (kind == P3Kind.TEST_CHAIN) candidate == "test" else
                    row.details.chainChoices.singleOrNull { it.id == candidate } != null
        P3Kind.STRICT_CHECK,P3Kind.STRICT_PAUSE,P3Kind.STRICT_RESUME ->
            snapshot.protectedTerminal(row, snapshot.at) && row.details.kind in setOf("node", "chain") &&
                candidate==kind.wire.substringAfter('.') &&
                when(kind){
                    P3Kind.STRICT_PAUSE -> row.state in setOf("ready", "blocked")
                    P3Kind.STRICT_RESUME -> row.state == "paused"
                    else -> row.state != "paused" || keepPaused != null
                }
        else -> false
    }
    return if (allowed) P3Request(P3Action.PREVIEW,row.id,candidate,snapshot.revision,kind=kind,pausedCheck=keepPaused) else null
}

@Composable
internal fun ProductObjectControls(
    packet: P2ReadSnapshot, row: P2Row, grants: ProductGrants, busy: Boolean, generation: Long,
    feed: StagedFeedRefresh?, secret: StagedCredential?, active: Boolean,
    preview: (P3Request) -> Unit, startFeed: (String) -> Unit, reviewFeed: (StagedFeedRefresh) -> Unit,
    clearFeed: () -> Unit, stage: (String, ByteArray) -> Unit, reviewSecret: (StagedCredential) -> Unit,
    clearSecret: () -> Unit, name: (String) -> String? = { null }, blockReason: ProductActionBlock? = null,
) {
    val scope = ProductObjectScope(packet, row, grants, generation, busy, active, blockReason)
    if (!scope.valid) return
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch ?: return
    key(scope.draft.credentialContext, epoch) {
        val dispatch = remember(scope.draft) { ProductObjectDispatch() }
        SideEffect { dispatch.bind(scope) }
        DisposableEffect(dispatch) { onDispose { dispatch.bind(null) } }
        fun live() = foreground.current(epoch) && dispatch.accepts(scope)
        fun request(candidate: P3Request) {
            if (foreground.current(epoch) && dispatch.preview(scope, candidate)) preview(candidate)
        }

        val offered = scope.feedFor(feed)
        val replacement = scope.credentialFor(secret)
        Column(verticalArrangement = Arrangement.spacedBy(WfV1Space.rowGap)) {
            when {
                active -> Text(stringResource(R.string.wf_object_pending))
                blockReason != null && scope.permitted.isNotEmpty() -> Text(stringResource(blockReason.message))
                busy && scope.permitted.isNotEmpty() -> Text(stringResource(R.string.wf_object_busy))
            }
            key(scope.draft) {
                when (packet.action) {
                    P2Capability.PROXIES -> {
                        if (row.details.kind == "chain") ProductChainControls(scope, ::request)
                        if (row.details.kind == "group" || row.details.kind == "chain" &&
                            P3Kind.UPDATE_APPROVED_CHAIN in scope.permitted) ProductMemberControls(scope, ::request)
                    }
                    P2Capability.STRICT -> ProductStrictControls(scope, ::request)
                    P2Capability.SUBSCRIPTIONS -> WfContentCard {
                        Text(stringResource(R.string.wf_object_feed_review))
                        when {
                            active -> Text(stringResource(R.string.wf_object_feed_pending))
                            P3Kind.REFRESH_FEED !in scope.permitted -> Text(stringResource(R.string.wf_object_feed_unavailable))
                            else -> P3FeedRefresh(
                                scope.blocked, offered,
                                start = { target -> if (live() && offered == null && target == row.id) startFeed(target) },
                                preview = { receipt ->
                                    if (foreground.current(epoch) && offered === receipt &&
                                        dispatch.review(scope, receipt, Instant.now())) reviewFeed(receipt)
                                },
                                dismiss = { if (live() && offered != null) clearFeed() }, source = row,
                            )
                        }
                    }
                    else -> Unit
                }
            }
            if (scope.subscription || packet.action == P2Capability.PROXIES &&
                row.details.kind in setOf("residential", "chain")) {
                when {
                    scope.subscription && offered != null -> Text(stringResource(R.string.wf_object_candidate_first))
                    scope.replace -> WfContentCard {
                        P4CredentialStaging(
                            scope.blocked, replacement,
                            send = { target, bytes ->
                                if (foreground.current(epoch) && replacement == null) dispatch.stage(scope, target, bytes, stage)
                                else bytes.fill(0)
                            },
                            preview = { receipt ->
                                if (foreground.current(epoch) && replacement === receipt &&
                                    dispatch.review(scope, receipt, Instant.now())) reviewSecret(receipt)
                            },
                            dismiss = { if (live() && replacement != null) clearSecret() },
                            source = row, subscription = scope.subscription, name = name, version = packet.revision,
                        )
                    }
                    else -> Text(stringResource(if (scope.subscription) R.string.wf_object_local_credential
                        else R.string.wf_object_no_credential))
                }
            }
        }
    }
}

internal fun ProductPhone.revocableBy(snapshot:P2ReadSnapshot, ownId:String):Boolean =
    snapshot.action==P2Capability.OVERVIEW && snapshot.productGrants.snapshotDetails &&
        "device.revoke" in snapshot.productGrants.actions && fullDeviceId.matches(ownId) &&
        snapshot.details.phones?.singleOrNull {it.id==id} === this && canRevoke &&
        if(self)id==ownId else id!=ownId && snapshot.details.role=="administrator"
