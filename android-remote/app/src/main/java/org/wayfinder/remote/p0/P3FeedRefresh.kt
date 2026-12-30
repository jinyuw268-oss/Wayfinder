package org.wayfinder.remote.p0

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import java.time.Instant
import org.json.JSONObject
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfFeedCandidate
import org.wayfinder.remote.p0.ui.v1.WfFeedImpactRow
import org.wayfinder.remote.p0.ui.v1.WfSectionTitle
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfWholeNumber

internal const val P3_FEED_STAGE = "wayfinder-feed-stage-v1.1"
internal const val P3_FEED_CAP = "subscription.stageRefresh"

internal fun approvedFeedChange(previous:String,siteEffect:Boolean?,credential:Boolean):Boolean =
    when {
        siteEffect==null -> false
        credential -> !siteEffect && previous=="credential"
        siteEffect -> previous in setOf("installed_siteRoutes","unconfigured_siteRoutes")
        else -> previous in setOf("installed","unconfigured")
    }

internal fun validFeedSecret(bytes:ByteArray):Boolean {
    if(bytes.size !in 1..1024)return false
    val value=runCatching { bytes.decodeToString(throwOnInvalidSequence=true) }.getOrNull() ?: return false
    return value.none { it.isWhitespace() || it.isISOControl() } && !value.contains("://")
}

internal enum class FeedApplication { CATALOG, GUARDED, LOCAL_ONLY }
internal data class FeedImpact(val id: String, val kind: String, val alias: String) {
    override fun toString() = "[private feed impact]"
}
internal data class StagedFeedRefresh(
    val target:String,val reference:String,val revision:Long,val targets:List<String>,
    val lastSuccess:Instant?,val observedAt:Instant,val added:Int,
    val removed:Int?=null,val identityChanged:Int?=null,val referenced:Int?=null,
    val replacesCredential:Boolean=false,
    val siteRoutingChanged:Boolean?=null,
    val reordered: Int? = null,
    val removedActive: Boolean? = null,
    val application: FeedApplication? = null,
    val impact: List<FeedImpact> = emptyList(),
    val dynamicGroups: Int? = null,
    val credentialExpiresAt: Instant? = null,
    val affected: FeedImpactList? = null,
) {
    override fun toString() = "[private staged feed reference]"
}

internal fun validImpactAlias(alias: String): Boolean =
    alias.trim() == alias && alias.toByteArray(Charsets.UTF_8).size in 1..96 &&
        alias.none { it in "@:/\\?#" } &&
        !alias.codePoints().anyMatch { Character.isISOControl(it) ||
            Character.getType(it) == Character.FORMAT.toInt() || it in 0xD800..0xDFFF }

/** No client inference from counts alone. The service must identify the exact
 * permitted form of application and disclose every guarded target in order. */
internal fun StagedFeedRefresh.consistentApplication(): Boolean {
    if (affected != null && !affected.matches(this)) return false
    if (dynamicGroups != null && dynamicGroups !in 1..50_000) return false
    if (added !in 0..1024 || removed == null || removed !in 0..1024 ||
        identityChanged == null || identityChanged !in 0..1024 || reordered == null ||
        reordered !in 0..1024 || referenced == null || referenced !in 0..50000 || removedActive == null ||
        siteRoutingChanged == null || !privateObjectId.matches(target) || !fullDeviceId.matches(reference) ||
        revision <= 0 || targets.distinct().sorted() != targets || target !in targets ||
        targets.any { !privateObjectId.matches(it) }) return false
    if (replacesCredential && (application != FeedApplication.CATALOG || added != 0 ||
        removed != 0 || identityChanged != 0 || reordered != 0 || siteRoutingChanged)) return false
    return when (application) {
        FeedApplication.CATALOG -> targets == listOf(target) && impact.isEmpty() &&
            referenced == 0 && !removedActive
        FeedApplication.GUARDED -> targets.size in 3..10 && added == 0 && removed == 0 &&
            identityChanged == 1 && reordered == 0 && !removedActive && !siteRoutingChanged &&
            referenced == impact.size && impact.map { it.id } == targets.filterNot { it == target } &&
            impact.count { it.kind == "chain" } == 1 && impact.count { it.kind == "terminal" } == impact.size - 1 &&
            impact.map { it.alias }.distinct().size == impact.size && impact.all { validImpactAlias(it.alias) }
        FeedApplication.LOCAL_ONLY -> impact.isEmpty() && targets == listOf(target)
        null -> false
    }
}

internal fun StagedFeedRefresh.canReviewAt(now: Instant): Boolean =
    application != FeedApplication.LOCAL_ONLY && consistentApplication() &&
        !observedAt.isAfter(now.plusSeconds(15)) && observedAt.isAfter(now.minusSeconds(120)) &&
        if (replacesCredential) stageCurrent(credentialExpiresAt, now) && credentialExpiresAt == observedAt.plusSeconds(120)
        else credentialExpiresAt == null

internal fun StagedFeedRefresh.matchesSource(packet: P2ReadSnapshot): Boolean =
    packet.action == P2Capability.SUBSCRIPTIONS && packet.revision == revision &&
        packet.rows.singleOrNull { it.id == target }?.allowsProductAction(P3Kind.REFRESH_FEED) == true

internal fun parseStagedFeedRefresh(reply:JSONObject,requestId:String,target:String,now:Instant,
    expiryRequested:Boolean=false, impactsRequested:Boolean=false):StagedFeedRefresh {
    require(!expiryRequested || !impactsRequested)
    require(reply.opt("requestId")==requestId)
    val keys=reply.keys().asSequence().toSet()
    when(reply.opt("status")){
        "denied" -> {
            require(keys==setOf("requestId","status"))
            throw LoginFailure(FailureLabel.FEED_DENIED)
        }
        "keptPrevious" -> {
            require(keys.all { it in setOf("requestId", "status", "reason") })
            val reason = reply.feedFailure()?.explanation ?: FailureLabel.FEED_UNKNOWN
            throw LoginFailure(FailureLabel.FEED_UNCHANGED, detail = reason)
        }
        "staged" -> require(keys==setOf("requestId","status","candidate"))
        else -> error("invalid stage status")
    }
    val item=reply.getJSONObject("candidate")
    val required=setOf("reference","revision","targets","observedAt","added")
    val fields=item.keys().asSequence().toSet()
    val extension = setOf("reordered", "removedActive", "application")
    require(fields.containsAll(required) && (fields-required).all{it in extension || expiryRequested && it == "expiresAt" ||
        impactsRequested && it == "affected" ||
        it in setOf("lastSuccess","removed","identityChanged","referenced","siteRoutingChanged","impact","dynamicGroups")})
    val extended = fields.any { it in extension || it == "impact" || it == "dynamicGroups" }
    if (extended) require(fields.containsAll(extension))
    if (impactsRequested) require(extended)
    fun count(key:String):Int? {
        if(!item.has(key)) return null
        val n=when(val v=item.opt(key)){is Int->v.toLong();is Long->v;else->error("invalid change count")}
        require(n in 0L..50000L)
        return n.toInt()
    }
    val ref=item.opt("reference") as? String ?: error("invalid reference")
    val rev=when(val x=item.opt("revision")){is Int->x.toLong();is Long->x;else->error("invalid revision")}
    val added=requireNotNull(count("added"))
    val prior=if(item.has("lastSuccess")) Instant.parse(item.opt("lastSuccess") as? String ?: error("invalid previous time"))
        else null
    val at=Instant.parse(item.opt("observedAt") as? String ?: error("invalid candidate time"))
    val list=item.getJSONArray("targets")
    require(fullDeviceId.matches(ref) && rev>0 && list.length() in 1..32 && added in 0..1024 &&
        (prior == null || !prior.isBefore(Instant.parse("2024-01-01T00:00:00Z")) && at.isAfter(prior)) &&
        !at.isBefore(now.minusSeconds(300)) && !at.isAfter(now.plusSeconds(15)))
    val affected=(0 until list.length()).map{list.opt(it) as? String ?: error("invalid affected target")}
    require(affected.distinct()==affected && affected.sorted()==affected &&
        affected.all(privateObjectId::matches) && target in affected)
    val application = if (!extended) null else when (item.opt("application")) {
        "catalog" -> FeedApplication.CATALOG
        "guarded" -> FeedApplication.GUARDED
        "localOnly" -> FeedApplication.LOCAL_ONLY
        else -> error("invalid application mode")
    }
    require(item.has("impact") == (application == FeedApplication.GUARDED))
    val impact = if (!item.has("impact")) emptyList() else item.getJSONArray("impact").let { objects ->
        require(objects.length() in 2..9)
        List(objects.length()) { index -> readFeedImpact(objects.getJSONObject(index)) }
    }
    val receipt = StagedFeedRefresh(target,ref,rev,affected,prior,at,added,
        count("removed"),count("identityChanged"),count("referenced"),
        siteRoutingChanged=if(item.has("siteRoutingChanged")) item.opt("siteRoutingChanged") as? Boolean ?: error("invalid site routing") else null,
        reordered=count("reordered"), removedActive=if (extended) item.opt("removedActive") as Boolean else null,
        application=application, impact=impact, dynamicGroups=count("dynamicGroups"),
        replacesCredential = expiryRequested, credentialExpiresAt = readStageExpiry(item, expiryRequested, now, at),
        affected = readFeedImpactList(item, impactsRequested))
    if (extended) require(receipt.consistentApplication())
    return receipt
}

@Composable
internal fun DynamicGroupImpact(receipt: StagedFeedRefresh) {
    receipt.dynamicGroups?.let {
        Text(stringResource(R.string.wf_feed_dynamic_impact, wfWholeNumber(it)))
    }
}

@Composable
internal fun GuardedFeedImpact(receipt: StagedFeedRefresh, names: List<Pair<String, String>>) {
    Text(stringResource(R.string.wf_feed_guarded))
    for (entry in receipt.impact) WfFeedImpactRow(entry, names)
    Text(stringResource(R.string.wf_feed_blocking))
}

@Composable
internal fun P3FeedRefresh(
    busy: Boolean, receipt: StagedFeedRefresh?, start: (String) -> Unit,
    preview: (StagedFeedRefresh) -> Unit, dismiss: () -> Unit, source: P2Row? = null,
) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        WfSectionTitle(R.string.wf_feed_refresh)
        Text(stringResource(R.string.wf_feed_description))
        when {
            source == null -> Text(stringResource(R.string.wf_feed_incomplete))
            receipt == null -> {
                Text(stringResource(R.string.wf_stage_feed_source, wfIsolated(source.alias)))
                WfAction(R.string.wf_feed_read, primary = false, enabled = !busy && privateObjectId.matches(source.id)) {
                    start(source.id)
                }
            }
            else -> WfFeedCandidate(receipt, source, busy, preview, dismiss)
        }
    }
}
