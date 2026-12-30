package org.wayfinder.remote.p0

import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.time.Instant
import org.json.JSONObject

internal const val REPLACE_NEW="wayfinder-replace-new-v1.1"
internal const val REPLACE_OLD="wayfinder-replace-old-v1.1"
internal const val RECOVER_DEVICE="wayfinder-recovery-v1.1"

internal val fullDeviceId=Regex("[a-f0-9]{64}")
private val approvalId=Regex("[A-Za-z0-9_-]{24,64}")
internal val shorterProof=Regex("[a-f0-9]{8}")

private fun p4Sign(label:String,parts:List<String>):ByteArray{
    val bytes=ByteArrayOutputStream()
    val out=DataOutputStream(bytes)
    out.write((label+"\u0000").toByteArray(Charsets.UTF_8))
    for (part in parts){
        val v=part.toByteArray(Charsets.UTF_8)
        out.writeInt(v.size)
        out.write(v)
    }
    return bytes.toByteArray()
}

internal class P4ReplacementEnvelope(
    val id:String,val proof:ByteArray,val scope:List<String>,val expires:Instant,
) {
    override fun toString()="[private replacement envelope]"
}

internal fun replacementEnvelope(envelope:JSONObject,binding:Binding,old:String,next:String,alias:String,now:Instant):P4ReplacementEnvelope{
    require(envelope.opt("routerId")==binding.routerId) { "ROUTER" }
    val q=requireNotNull(envelope.optJSONObject("challenge")) { "ENVELOPE" }
    val id=q.replacementText("id")
    val nonce=q.replacementText("nonce")
    val trust=q.replacementText("trustIdentity")
    val channel=q.replacementText("channel")
    require(approvalId.matches(id)&&approvalId.matches(nonce)&&approvalId.matches(trust)&&fullDeviceId.matches(channel)) { "BINDING" }
    val oldEpoch=try{q.positive("epoch")}catch(_:Exception){throw IllegalArgumentException("EPOCH")}
    val generation=try{q.positive("oldGeneration")}catch(_:Exception){throw IllegalArgumentException("GENERATION")}
    val expires=q.replacementText("expiresAt")
    val expiry=try{Instant.parse(expires)}catch(_:Exception){throw IllegalArgumentException("TIMESTAMP")}
    val scope=try{q.safeScope()}catch(_:Exception){throw IllegalArgumentException("SCOPE")}
    require(fullDeviceId.matches(old)&&fullDeviceId.matches(next)&&old!=next&&q.opt("oldDeviceId")==old&&
        q.opt("newDeviceId")==next) { "DEVICE" }
    require(q.opt("alias")==alias&&validDeviceAlias(alias)) { "ALIAS" }
    require(expiry.isAfter(now)&&!expiry.isAfter(now.plusSeconds(125))) { "EXPIRY" }
    val sig=p4Sign("wayfinder-voluntary-device-replacement-v1",
        listOf(id,nonce,trust,channel,old,next,alias,oldEpoch.toString(),generation.toString(),scope.joinToString("|"),expires))
    return P4ReplacementEnvelope(id,sig,scope,expiry)
}

private fun JSONObject.replacementText(key:String):String=opt(key) as? String ?: throw IllegalArgumentException("FIELDS")

// Only recognized local validation failures can select a more specific explanation.
internal fun replacementFailureLabel(failure: Exception): FailureLabel = when (failure.message) {
    "ROUTER" -> FailureLabel.REPLACE_ROUTER
    "BINDING" -> FailureLabel.REPLACE_BINDING
    "EPOCH", "GENERATION" -> FailureLabel.REPLACE_AUTHORITY
    "SCOPE" -> FailureLabel.REPLACE_SCOPE
    "DEVICE" -> FailureLabel.REPLACE_DEVICE
    "ALIAS" -> FailureLabel.REPLACE_ALIAS
    "EXPIRY" -> FailureLabel.REPLACE_EXPIRY
    "TIMESTAMP" -> FailureLabel.REPLACE_TIME
    else -> FailureLabel.REPLACE_CHALLENGE
}

internal class ReplacementReceipt(val id:String,val device:String,val code:String,val scope:List<String>,val expires:Instant){
    override fun toString()="[private replacement receipt]"
}

internal const val PRODUCT_RECOVER_WEB_KEY = "wayfinder-recovery-webkey-v1.1"

internal enum class RecoveryFactorMode { SEPARATE_SIGNER, WEB_KEY }

internal class FactorPrompt(
    val channel: String, val until: Instant, val webKeyOrigin: String? = null, val webKeyChallenge: String? = null,
) {
    init { require(fullDeviceId.matches(channel) && (webKeyOrigin == null) == (webKeyChallenge == null)) }
    override fun toString() = "[private independent verification prompt]"
}

private val externalRecoveryDNS = Regex("(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]")

internal fun verifiedWebKeyOrigin(raw: String, binding: Binding): Boolean {
    if (raw.length > 180) return false
    val uri = runCatching { java.net.URI(raw) }.getOrNull() ?: return false
    val host = uri.host ?: return false
    return raw == "https://$host" && externalRecoveryDNS.matches(host) &&
        !host.endsWith(".cloudflareaccess.com") && host != binding.origin.host && host != binding.issuer.host
}

internal fun recoveryFactorPrompt(
    packet: org.json.JSONObject, binding: Binding, mode: RecoveryFactorMode, now: Instant,
): FactorPrompt {
    require(packet.opt("routerId") == binding.routerId)
    val cutoff = Instant.parse(packet.getString("expiresAt"))
    val channel = packet.getString("channel")
    val fields = packet.keys().asSequence().toSet()
    val base = setOf("routerId", "channel", "expiresAt")
    require(cutoff.isAfter(now) && !cutoff.isAfter(now.plusSeconds(if (mode == RecoveryFactorMode.WEB_KEY) 29 else 50)))
    if (mode == RecoveryFactorMode.SEPARATE_SIGNER) {
        require(fields == base)
        return FactorPrompt(channel, cutoff)
    }
    require(fields == base + setOf("webKeyOrigin", "webKeyChallenge"))
    val origin = packet.getString("webKeyOrigin")
    val challenge = packet.getString("webKeyChallenge")
    require(verifiedWebKeyOrigin(origin, binding) && Regex("[A-Za-z0-9_-]{43}").matches(challenge) &&
        java.util.Base64.getUrlDecoder().decode(challenge).let {
            it.size == 32 && java.util.Base64.getUrlEncoder().withoutPadding().encodeToString(it) == challenge
        })
    return FactorPrompt(channel, cutoff, origin, challenge)
}


internal enum class RecoveryMode(val wire:String) { REDEEM("redeem"), REISSUE("reissue"), CONFIRM("confirm") }

internal class RecoveryReply(val outcome:String,val device:String,val revoked:Int,val successor:String?){
    override fun toString()="[private recovery reply]"
}

internal fun recoveryProof(q:JSONObject,prompt:FactorPrompt,device:String,alias:String,now:Instant):ByteArray {
    val id=q.field("id")
    val nonce=q.field("nonce")
    val trust=q.field("trustIdentity")
    val channel=q.field("channel")
    val principal=q.field("principalDigest")
    val epoch=q.positive("epoch")
    val expiry=q.field("expiresAt")
    val expires=Instant.parse(expiry)
    val scope=q.safeScope()
    require(approvalId.matches(id)&&approvalId.matches(nonce)&&approvalId.matches(trust)&&channel==prompt.channel&&
        fullDeviceId.matches(principal)&&q.opt("deviceId")==device&&q.opt("alias")==alias&&validDeviceAlias(alias)&&
        expires.isAfter(now)&&!expires.isAfter(now.plusSeconds(95)))
    return p4Sign("wayfinder-emergency-recovery-v1",
        listOf(id,nonce,trust,channel,principal,device,alias,scope.joinToString("|"),epoch.toString(),expiry))
}

internal fun parseRecoveryReply(q:JSONObject,expected:RecoveryMode,device:String):RecoveryReply{
    val status=q.field("status")
    val actual=q.field("deviceId")
    val revoked=if(q.has("revokedCount"))q.opt("revokedCount") as? Int ?: error("invalid number of effective revocations") else 0
    val code=if(q.has("successorCode"))q.field("successorCode") else null
    require(actual==device && revoked in 0..64)
    when(expected){
        RecoveryMode.REDEEM->require(status=="recovered" && code!=null && validInvitation(code))
        RecoveryMode.REISSUE->require(status=="reissued" && revoked==0 && code!=null && validInvitation(code))
        RecoveryMode.CONFIRM->require(status=="saved" && revoked==0 && code==null)
    }
    return RecoveryReply(status,actual,revoked,code)
}

private fun JSONObject.safeScope():List<String>{
    val a=getJSONArray("scope")
    require(a.length() in 1..64)
    val scope=(0 until a.length()).map { index->a.opt(index) as? String ?: error("invalid recovery scope") }
    require(scope.distinct()==scope && scope.sorted()==scope && scope.all(privateObjectId::matches))
    return scope
}
private fun JSONObject.field(k:String):String=opt(k) as? String ?: error("expected private protocol field")
private fun JSONObject.positive(k:String):Long=when(val v=opt(k)){
    is Int->v.toLong()
    is Long->v
    else->error("expected private protocol generation")
}.also {require(it>0)}