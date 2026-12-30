package org.wayfinder.remote.p0

import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.time.Instant
import org.json.JSONObject

internal const val P3_SUBPROTOCOL = "wayfinder-maintenance-v1.1"
internal const val P3_KIND = "strict.changeExit"
internal enum class P3Kind(val wire: String) {
    PROTECTED_EXIT(P3_KIND),
    SELECT_APPROVED_MEMBER("proxy.select"),
    UPDATE_APPROVED_CHAIN("chain.update"),
    TEST_CHAIN("chain.test"),
    EDIT_CHAIN("chain.edit"),
    REFRESH_FEED("subscription.refresh"),
    REPLACE_CREDENTIAL("exit.replaceSecret"),
    STRICT_CHECK("strict.check"),
    STRICT_PAUSE("strict.pause"),
    STRICT_RESUME("strict.resume"),
}

internal enum class P3Action(val wire: String) {
    PREVIEW("change.preview"), APPLY("change.apply"), STATUS("change.status"),
    CONFIRM("change.confirm"), ROLLBACK("change.rollback"),
}

internal val privateObjectId = Regex("[A-Za-z0-9_-]{1,64}")
private val digestId = Regex("[a-f0-9]{64}")
private val transactionPhases = setOf("preview","preparing","awaitingConfirmation","committing","confirmed",
    "rollingBack","rolledBack","needsLocal","expired","conflict")

internal data class P3Object(
    val id: String, val revision: Long, val old: String, val next: String, val guarded: Boolean, val hops: Int,
)
internal data class P3Reference(val id: String,val digest: String) {
    fun valid() = privateObjectId.matches(id) && digestId.matches(digest)
}
internal data class P3Plan(
    val ref: P3Reference, val challenge: String, val deviceId: String, val generation: Long,
    val created: Instant, val expiresText: String, val expires: Instant, val rows: List<P3Object>,
    val kind:P3Kind=P3Kind.PROTECTED_EXIT,
) {
    fun signInput(): ByteArray {
        val out = ByteArrayOutputStream()
        val data = DataOutputStream(out)
        data.write("wayfinder-maintenance-confirm-v1\u0000".toByteArray(Charsets.UTF_8))
        listOf(ref.id,ref.digest,challenge,deviceId,generation.toString(),expiresText).forEach {
            val element = it.toByteArray(Charsets.UTF_8)
            data.writeInt(element.size)
            data.write(element)
        }
        return out.toByteArray()
    }
}

internal data class P3Outcome(val id: String,val phase: String,val serverAt: Instant,val confirmBy: Instant?)
internal data class P3Reply(
    val plan: P3Plan? = null, val outcome: P3Outcome? = null, val error: String? = null, val retryable: Boolean = false,
)

internal data class P3Request @JvmOverloads constructor(
    val action: P3Action, val target: String = "", val candidate: String = "", val revision: Long = 0,
    val ref: P3Reference? = null, val plan: P3Plan? = null, val idempotency: String? = null,
    val kind:P3Kind=P3Kind.PROTECTED_EXIT,
    val expectedTargets:List<String>?=null,
    val feedSiteRoutingChanged:Boolean?=null,
    val feedSecret:Boolean=false,
    val feedReview: StagedFeedRefresh? = null,
    val pausedCheck: ProductPausedCheck? = null,
) {
    fun packet(id: String, keys: DeviceKeys, now: Instant): JSONObject {
        require(privateObjectId.matches(id))
        val out = JSONObject().put("requestId",id).put("action",action.wire)
        when (action) {
            P3Action.PREVIEW -> {
                require(privateObjectId.matches(target) && privateObjectId.matches(candidate) && revision > 0L && ref == null && plan == null)
                if (kind == P3Kind.TEST_CHAIN) require(candidate == "test")
                out.put("kind",kind.wire).put("targetId",target).put("candidateId",candidate).put("expectedRevision",revision)
            }
            else -> {
                val reference = requireNotNull(ref)
                require(reference.valid())
                out.put("operationId",reference.id).put("digest",reference.digest)
                if (action == P3Action.APPLY) {
                    val ready = requireNotNull(plan)
                    val key = requireNotNull(idempotency)
                    require(ready.ref == reference && now.isBefore(ready.expires) &&
                        ready.deviceId == sha256(keys.publicKey()).hex() && privateObjectId.matches(key) && key.length >= 16)
                    out.put("idempotencyKey",key).put("confirmation",keys.sign(ready.signInput()).url64())
                } else require(plan == null && idempotency == null)
            }
        }
        return out
    }
}

internal fun credentialPreviewRequest(receipt: StagedCredential): P3Request =
    P3Request(P3Action.PREVIEW, receipt.target, receipt.reference, receipt.revision,
        kind = P3Kind.REPLACE_CREDENTIAL, expectedTargets = receipt.targets.toList())

internal fun feedPreviewRequest(receipt: StagedFeedRefresh): P3Request =
    P3Request(P3Action.PREVIEW, receipt.target, receipt.reference, receipt.revision,
        kind = P3Kind.REFRESH_FEED, expectedTargets = receipt.targets.toList(),
        feedSiteRoutingChanged = receipt.siteRoutingChanged, feedSecret = receipt.replacesCredential,
        feedReview = receipt)

internal fun StagedFeedRefresh.matchesProductPlan(rows: List<P3Object>, now: Instant): Boolean {
    if (!canReviewAt(now) || rows.map { it.id } != targets ||
        rows.any { it.revision != revision || it.next != reference }) return false
    return when (application) {
        FeedApplication.CATALOG -> rows.single().let {
            !it.guarded && it.hops == 0 && approvedFeedChange(it.old, siteRoutingChanged, replacesCredential)
        }
        FeedApplication.GUARDED -> rows.all { it.guarded && it.hops == 2 && it.old == "guardedFeed" }
        else -> false
    }
}

/** Bind the preview to the already-held staged receipt, not the latest
 * response alone. Only this shared, guarded write-only field may change. */
internal fun requireCredentialPreviewScope(q: P3Request, rows: List<P3Object>) {
    val expected = requireNotNull(q.expectedTargets)
    require(q.action == P3Action.PREVIEW && q.kind == P3Kind.REPLACE_CREDENTIAL &&
        q.revision > 0 && digestId.matches(q.candidate) && expected.size in 1..32 &&
        expected.distinct() == expected && expected.sorted() == expected &&
        expected.all(privateObjectId::matches) && q.target in expected &&
        rows.map { it.id } == expected &&
        rows.all { it.guarded && it.hops in 1..2 && it.revision > 0 &&
            digestId.matches(it.old) && it.old != it.next && it.next == q.candidate } &&
        rows.any { it.id == q.target && it.revision == q.revision })
}

internal fun <T> credentialPreviewOrRefuse(block: () -> T): T =
    try {
        block()
    } catch (_: Exception) {
        // Never propagate JSONObject or timestamp exception messages/causes.
        throw LoginFailure(FailureLabel.PLAN_INVALID)
    }

internal fun readMaintenance(wire: JSONObject, q: P3Request,id: String,deviceId: String,now:Instant):P3Reply =
    if (q.action == P3Action.PREVIEW && q.kind == P3Kind.REPLACE_CREDENTIAL)
        credentialPreviewOrRefuse { readMaintenanceReply(wire, q, id, deviceId, now) }
    else readMaintenanceReply(wire, q, id, deviceId, now)

private fun readMaintenanceReply(wire: JSONObject, q: P3Request,id: String,deviceId: String,now:Instant):P3Reply {
    require(wire.opt("requestId") == id && wire.keys().asSequence().all {
        it in setOf("requestId", "status", "error", "preview", "outcome", "retryable")
    })
    val status=wire.text("status")
    require(status=="ok" || status=="error")
    val errorCode = if(status=="error") wire.text("error") else null
    require(errorCode==null || errorCode in setOf("forbidden","staleRevision","approvalExpired","unsupported","guardUnhealthy","localActionRequired","unavailable"))
    // Older services omit this hint. It may guide a manual read, never a replay of a signed write.
    val retryable = if (wire.has("retryable")) {
        require(errorCode != null)
        wire.opt("retryable") as? Boolean ?: error("invalid retry hint")
    } else false
    if (retryable) require(errorCode == "unavailable" && q.action in setOf(P3Action.PREVIEW, P3Action.STATUS) &&
        !wire.has("outcome") && !wire.has("preview"))
    val outcome = wire.optJSONObject("outcome")?.let { raw ->
        val outcomeId=raw.text("id")
        val phase=raw.text("phase")
        val stamp=Instant.parse(raw.text("at"))
        require(q.action != P3Action.PREVIEW && q.ref?.id==outcomeId && phase in transactionPhases && !stamp.isAfter(now.plusSeconds(30)))
        val until=raw.opt("confirmBy")?.let { Instant.parse(it as? String ?: error("invalid deadline")) }
        if(phase=="awaitingConfirmation") require(until!=null && until.isAfter(stamp) && !until.isAfter(stamp.plusSeconds(62)))
        P3Outcome(outcomeId,phase,stamp,until)
    }
    val plan=wire.optJSONObject("preview")?.let { raw ->
        require(q.action==P3Action.PREVIEW && errorCode==null)
        val ref=P3Reference(raw.text("id"),raw.text("digest"))
        val nonce=raw.text("challenge")
        val actor=raw.getJSONObject("actor")
        val intent=raw.getJSONObject("intent")
        val credential = q.kind == P3Kind.REPLACE_CREDENTIAL
        val exactFields = credential || q.kind in inPlaceChainActions ||
            q.kind == P3Kind.REFRESH_FEED || q.kind == P3Kind.STRICT_CHECK
        if (exactFields) {
            require(raw.keys().asSequence().toSet() ==
                setOf("id", "digest", "challenge", "actor", "intent", "createdAt", "expiresAt", "changes"))
            require(actor.keys().asSequence().toSet() == setOf("deviceId", "generation") &&
                intent.keys().asSequence().toSet() == setOf("kind", "targetId", "candidateId", "expectedRevision"))
        }
        val created=Instant.parse(raw.text("createdAt"))
        val until=raw.text("expiresAt")
        val expires=Instant.parse(until)
        val generation=actor.integer("generation")
        require(privateObjectId.matches(ref.id) && digestId.matches(ref.digest) && privateObjectId.matches(nonce) &&
            actor.text("deviceId")==deviceId && generation>0 &&
            intent.opt("kind")==q.kind.wire && intent.opt("targetId")==q.target && intent.opt("candidateId")==q.candidate &&
            intent.integer("expectedRevision")==q.revision &&
            !created.isAfter(now.plusSeconds(15)) && expires.isAfter(now) &&
            expires.isAfter(created) && !expires.isAfter(created.plusSeconds(125)))
        val rows=raw.getJSONArray("changes")
        require(rows.length() in 1..32)
        val seen=mutableSetOf<String>()
        val list=(0 until rows.length()).map{index->
            val change=rows.getJSONObject(index)
            if (exactFields) {
                require(change.keys().asSequence().toSet() ==
                    setOf("objectId", "revision", "previous", "next", "protected", "requiredHops"))
            }
            val objectId=change.text("objectId")
            val previous=change.text("previous")
            val next=change.text("next")
            val hops=change.integer("requiredHops")
            val protection=(change.opt("protected") as? Boolean) ?: error("expected guard indication")
            val version=change.integer("revision")
            require(privateObjectId.matches(objectId) && seen.add(objectId) &&
                privateObjectId.matches(previous) && privateObjectId.matches(next) && previous!=next &&
                version>0 && (if(protection) hops in 1L..2L else hops==0L))
            P3Object(objectId,version,previous,next,protection,hops.toInt())
        }
        require(list.any { it.id==q.target && it.revision==q.revision && it.next==q.candidate &&
            (it.guarded || q.kind in setOf(P3Kind.REFRESH_FEED,P3Kind.SELECT_APPROVED_MEMBER)) })
        if (q.kind in strictControlActions) require(list.size==1 && list.single().guarded &&
            q.candidate==q.kind.wire.substringAfter('.'))
        if (q.kind == P3Kind.STRICT_CHECK) {
            if (q.pausedCheck == null) require(list.single().old == "active")
            else require(q.pausedCheck.matches(list))
        }
        if (q.kind in inPlaceChainActions) require(list.zipWithNext().all { (left, right) -> left.id < right.id })
        if (q.kind in inPlaceChainActions || q.kind == P3Kind.UPDATE_APPROVED_CHAIN)
            require(q.matchesChainScope(list))
        if(q.kind==P3Kind.REFRESH_FEED){
            require(q.expectedTargets!=null && list.map { it.id }==q.expectedTargets &&
                list.all { it.next==q.candidate })
            val reviewed = requireNotNull(q.feedReview)
            require(q == feedPreviewRequest(reviewed) && reviewed.matchesProductPlan(list, now))
        }
        if (credential) requireCredentialPreviewScope(q, list)
        P3Plan(ref,nonce,deviceId,generation,created,until,expires,list,q.kind)
    }
    if(errorCode==null) require(if(q.action==P3Action.PREVIEW) plan!=null && outcome==null else outcome!=null && plan==null)
    return P3Reply(plan, outcome, errorCode, retryable)
}

private fun JSONObject.text(k:String):String=opt(k) as? String ?: error("expected text")
private fun JSONObject.integer(k:String):Long=when(val v=opt(k)){
    is Int -> v.toLong()
    is Long -> v
    else -> error("expected integer")
}
