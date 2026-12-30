package org.wayfinder.remote.p0

import org.json.JSONObject
import java.io.IOException
import java.time.Duration
import java.time.Instant

internal object ProductRecoveryExchange {
    fun requireReplacementNew(previous: String, alias: String) {
        if(!fullDeviceId.matches(previous) || !validDeviceAlias(alias))throw LoginFailure(FailureLabel.REPLACE_INVALID)
    }

    fun requireReplacementOld(operation: String, newDevice: String, code: String) {
        if(!privateObjectId.matches(operation) || !fullDeviceId.matches(newDevice) ||
        !shorterProof.matches(code))throw LoginFailure(FailureLabel.REPLACE_MATERIAL)
    }

    fun requireRecovery(mode: RecoveryMode, code: String, alias: String) {
        if((mode!=RecoveryMode.REISSUE && !validInvitation(code)) ||
        (mode==RecoveryMode.REDEEM && !validDeviceAlias(alias))) throw LoginFailure(FailureLabel.RECOVERY_INVALID)
    }

    fun replacementNew(
        binding: Binding, previous: String, alias: String, publicKey: () -> ByteArray,
        sign: (ByteArray) -> ByteArray, live: () -> Boolean, send: (JSONObject) -> Unit, receive: () -> JSONObject,
    ): ReplacementReceipt {
        requireReplacementNew(previous,alias)
        val key=publicKey()
        val next=sha256(key).hex()
        send(JSONObject().put("protocolMajor",1).put("protocolMinor",1).put("oldDeviceId",previous).put("publicKey",key.url64()).put("alias",alias))
        val input=try{receive()}catch(_:Exception){throw LoginFailure(FailureLabel.REPLACE_NO_CHALLENGE)}
        val challenge=try{replacementEnvelope(input,binding,previous,next,alias,Instant.now())}
            catch(e:Exception){throw LoginFailure(replacementFailureLabel(e))}
        if(!live())throw LoginFailure(FailureLabel.REPLACE_CANCELED)
        send(JSONObject().put("signature",sign(challenge.proof).url64()))
        val result=try{receive()}catch(_:Exception){throw LoginFailure(FailureLabel.REPLACE_PROOF)}
        val code=sha256(challenge.proof).hex().take(8)
        if(result.opt("status")!="awaitingOldDevice" || result.opt("operationId")!=challenge.id ||
            result.opt("newDeviceId")!=next || result.opt("code")!=code)throw LoginFailure(FailureLabel.REPLACE_RECEIPT)
        return ReplacementReceipt(challenge.id,next,code,challenge.scope,challenge.expires)
    }

    fun identity(
        binding: Binding, publicKey: () -> ByteArray, sign: (ByteArray) -> ByteArray,
        send: (JSONObject) -> Unit, receive: () -> JSONObject,
        attempt: ProductIdentityAttempt? = null,
    ): Pair<JSONObject, Challenge> {
        try {
            val id=sha256(publicKey()).hex()
            send(JSONObject().put("protocolMajor",1).put("deviceId",id))
            val j=receive()
            requireProtocolMajor(j)
            val ch=Challenge(j.getString("routerId"),j.getString("deviceId"),j.getString("sessionId"),
                j.getString("identityHash"),j.getString("nonce"),j.getString("expiresAt"))
            requireRouterClock(Instant.parse(ch.expiresAt), Instant.now())
            ch.check(binding,id,Instant.now())
            send(JSONObject().put("signature",sign(ch.signatureInput()).url64()))
            val ready=receive()
            refusalOf(ready)?.let { failure ->
                attempt?.refused(failure)
                throw failure
            }
            requireProtocolMajor(ready)
            require(ready.getString("routerId")==binding.routerId &&
                ready.getString("sessionId")==ch.sessionId && Instant.parse(ready.getString("expiresAt")).isAfter(Instant.now()))
            return ready to ch
        } catch (failure: LoginFailure) {
            throw failure
        } catch (failure: IOException) {
            // Either side of the proof can lose the transport. Only a reply states a refusal.
            throw channelFailure(FailureLabel.DEVICE_CHECK, failure, identityRejected = false)
        } catch (_: Exception) {
            throw LoginFailure(FailureLabel.DEVICE_DENIED)
        }
    }

    private fun requireProtocolMajor(reply: JSONObject) {
        val major = reply.getInt("protocolMajor")
        if (major != 1) throw versionFailure(major)
    }

    // A challenge lasts at most 15 seconds on the router, so its expiry shows the router clock.
    private fun requireRouterClock(expires: Instant, now: Instant) {
        if (!expires.isAfter(now) || expires.isAfter(now.plusSeconds(60)))
            throw clockFailure(Duration.between(now, expires.minusSeconds(15)))
    }

    fun replacementOld(
        ready: JSONObject, operation: String, newDevice: String, code: String,
        send: (JSONObject) -> Unit, receive: () -> JSONObject,
    ) {
        requireReplacementOld(operation,newDevice,code)
        require(channelOffers(ready,"device.replace"))
        send(JSONObject().put("operationId",operation).put("newDeviceId",newDevice).put("code",code))
        val result=receive()
        require(result.opt("status")=="replaced" && result.opt("operationId")==operation && result.opt("newDeviceId")==newDevice)
    }

    fun authority(ready: JSONObject, challenge: Challenge, elapsedMillis: () -> Long): ProductAuthorityLease {
        val list = ready.getJSONArray("capabilities")
        val capabilities = availableP2Read(ready.getInt("protocolMajor"), ready.getInt("protocolMinor"), list)
        val grants = ProductGrants.fromAdvertised((0 until list.length()).map { list.getString(it) }.toSet())
        // This exact namespace already validated Access, pinned TLS, device signature,
        // challenge and current local authority. No business data was requested.
        return ProductAuthorityLease.verified(Instant.parse(ready.getString("expiresAt")), Instant.now(), elapsedMillis(), grants, capabilities,
            IntegratedDiagnosticOffer.from((0 until list.length()).map{list.getString(it)},challenge))
    }

    fun recovery(
        binding: Binding, mode: RecoveryMode, code: String, alias: String, factorMode: RecoveryFactorMode,
        publicKey: () -> ByteArray, sign: (ByteArray) -> ByteArray, live: () -> Boolean,
        send: (JSONObject) -> Unit, receive: () -> JSONObject, factor: (FactorPrompt) -> String,
    ): RecoveryReply {
        requireRecovery(mode, code, alias)
        val key=publicKey()
        val device=sha256(key).hex()
        val prompt = recoveryFactorPrompt(receive(), binding, factorMode, Instant.now())
        var assertion=factor(prompt)
        try {
            require(assertion.length in 16..4096 && assertion.none { it.isISOControl() } &&
                (factorMode == RecoveryFactorMode.WEB_KEY) == assertion.startsWith("wf-webauthn1.") &&
                live() && prompt.until.isAfter(Instant.now()))
            val begin=JSONObject().put("mode",mode.wire).put("factorAssertion",assertion)
            if(mode!=RecoveryMode.REISSUE)begin.put("code",code)
            when(mode){
                RecoveryMode.REDEEM->begin.put("publicKey",key.url64()).put("alias",alias)
                else->begin.put("deviceId",device)
            }
            send(begin)
        } finally { assertion="" }
        val next=receive()
        val signed=if(mode==RecoveryMode.REDEEM)recoveryProof(next,prompt,device,alias,Instant.now()) else {
            require(next.getInt("protocolMajor")==1)
            val auth=Challenge(next.getString("routerId"),next.getString("deviceId"),next.getString("sessionId"),
                next.getString("identityHash"),next.getString("nonce"),next.getString("expiresAt"))
            auth.check(binding,device,Instant.now())
            auth.signatureInput()
        }
        if(!live())throw LoginFailure(FailureLabel.RECOVERY_ABORTED)
        send(JSONObject().put("signature",sign(signed).url64()))
        return parseRecoveryReply(receive(),mode,device)
    }
}
