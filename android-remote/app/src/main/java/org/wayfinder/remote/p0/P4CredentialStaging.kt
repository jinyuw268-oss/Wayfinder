package org.wayfinder.remote.p0

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import java.time.Instant
import org.json.JSONObject
import org.wayfinder.remote.p0.ui.v1.WfCredentialForm

internal const val P4_CREDENTIAL_STAGE = "wayfinder-credential-stage-v1.1"
internal const val P4_CREDENTIAL_CAP = "exit.stageReplacement"

internal class StagedCredential(val target:String,val reference:String,val revision:Long,val targets:List<String>,
    val expiresAt: Instant? = null){
    override fun toString()="[private staged credential reference]"
}

internal fun parseStagedCredential(reply:JSONObject,requestId:String,target:String,
    expiryRequested:Boolean=false, now:Instant=Instant.now()):StagedCredential {
    require(reply.opt("requestId")==requestId && reply.keys().asSequence().all{it in setOf("requestId","status","candidate")})
    if(reply.opt("status")=="denied"){
        require(!reply.has("candidate"))
        throw CredentialStageIssue.DENIED.failure()
    }
    require(reply.opt("status")=="staged")
    val item=reply.getJSONObject("candidate")
    val expiresAt = readStageExpiry(item, expiryRequested, now)
    require(item.keys().asSequence().toSet() == if (expiryRequested)
        setOf("reference","revision","targets","expiresAt") else setOf("reference","revision","targets"))
    val ref=item.opt("reference") as? String ?: error("invalid candidate")
    val rev=when(val x=item.opt("revision")){is Int->x.toLong();is Long->x;else->error("invalid revision")}
    val list=item.getJSONArray("targets")
    require(fullDeviceId.matches(ref) && rev>0 && list.length() in 1..32)
    val affected=(0 until list.length()).map{list.opt(it) as? String ?: error("invalid affected target")}
    require(affected.distinct()==affected && affected.sorted()==affected && affected.all(privateObjectId::matches) && target in affected)
    return StagedCredential(target,ref,rev,affected,expiresAt)
}

@Composable
internal fun P4CredentialStaging(
    busy: Boolean,
    receipt: StagedCredential?,
    send: (String, ByteArray) -> Unit,
    preview: (StagedCredential) -> Unit,
    dismiss: () -> Unit,
    source: P2Row? = null,
    subscription: Boolean = false,
    name: (String) -> String? = { null },
    version: Long? = null,
) {
    val title = if (subscription) stringResource(R.string.wf_stage_feed_title)
        else stringResource(R.string.wf_edition_credential_title)
    WfCredentialForm(
        title, busy, receipt, send, preview, dismiss, source, subscription, name, version,
    )
}
