package org.wayfinder.remote.p0

import java.io.IOException
import java.nio.ByteBuffer
import java.nio.charset.CodingErrorAction
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.time.Instant
import java.util.UUID
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.SSLContext
import javax.net.ssl.X509TrustManager
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.json.JSONObject

internal class PinTrust(private val pin: String) : X509TrustManager {
    /** Set once the router certificate was refused, to tell that apart from a broken connection. */
    @Volatile var rejected = false
        private set

    override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) {
        throw CertificateException("server certificate required")
    }

    override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
        try {
            verifyLeaf(chain)
        } catch (failure: CertificateException) {
            rejected = true
            throw failure
        }
    }

    private fun verifyLeaf(chain: Array<X509Certificate>) {
        if (chain.size != 1) throw CertificateException("expected a dedicated router leaf")
        val leaf = chain[0]
        leaf.checkValidity()
        if (!MessageDigest.isEqual(sha256(leaf.encoded).hex().toByteArray(Charsets.US_ASCII),pin.toByteArray(Charsets.US_ASCII)) ||
            leaf.basicConstraints != -1 ||
            leaf.keyUsage?.getOrNull(0) != true ||
            leaf.extendedKeyUsage?.contains("1.3.6.1.5.5.7.3.1") != true ||
            leaf.issuerX500Principal != leaf.subjectX500Principal) throw CertificateException("router identity rejected")
        try {
            leaf.verify(leaf.publicKey)
        } catch (_: Exception) {
            throw CertificateException("router certificate invalid")
        }
    }
}

private class SocketPipe(private val subprotocol: String?, private val longWindow: Boolean) : WebSocketListener() {
    private val fragments = ArrayBlockingQueue<ByteArray>(32)
    private val ready = CountDownLatch(1)
    private val closed = AtomicBoolean(false)
    private val created = System.nanoTime()
    @Volatile private var opened = false
    @Volatile private var responseCode = 0

    fun await() {
        if (!ready.await(8,TimeUnit.SECONDS) || !opened) throw upgradeFailure(responseCode)
    }

    fun next(): ByteArray {
        val deadline = created + TimeUnit.SECONDS.toNanos(if (longWindow) 55 else 25)
        while (System.nanoTime() < deadline) {
            fragments.poll(100,TimeUnit.MILLISECONDS)?.let { return it }
            if (closed.get()) break
        }
        throw IOException("WSS ended")
    }

    override fun onOpen(webSocket: WebSocket,response: Response) {
        val offers = response.headers("Sec-WebSocket-Protocol")
        val expected: List<String> = if (subprotocol == null) emptyList() else listOf(subprotocol)
        if (offers != expected) {
            responseCode = response.code
            fail(webSocket)
            return
        }
        opened = true
        ready.countDown()
    }
    override fun onMessage(webSocket: WebSocket,text: String) = fail(webSocket)
    override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
        if (bytes.size !in 1..MAX_WSS_FRAGMENT || !fragments.offer(bytes.toByteArray())) fail(webSocket)
    }

    private fun fail(w: WebSocket) {
        closed.set(true)
        ready.countDown()
        w.cancel()
    }

    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
        closed.set(true)
        webSocket.close(1000,null)
    }
    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
        closed.set(true)
        ready.countDown()
    }
    override fun onFailure(webSocket: WebSocket,t: Throwable,response: Response?) {
        responseCode=response?.code ?: 0
        closed.set(true)
        ready.countDown()
    }
}

internal class SnapshotClient(
    private val http: OkHttpClient,
    private val observeIdentity: (Binding) -> ProductIdentityAttempt? = { null },
) {
    @Volatile private var socket: WebSocket? = null
    fun cancel() { socket?.cancel() }

    fun inspectProductAuthority(
        binding: Binding, token: Token, keys: DeviceKeys, mayContinue: () -> Boolean,
        elapsedMillis: () -> Long,
    ): ProductAuthorityLease {
        return exchangeWithIdentity(binding, token, keys, mayContinue, P2_READ_SUBPROTOCOL) { _, ready, challenge ->
            ProductRecoveryExchange.authority(ready,challenge,elapsedMillis)
        }
    }

    fun measureFixedDiagnostic(
        binding: Binding, token: Token, keys: DeviceKeys, offer: IntegratedDiagnosticOffer, requestId: String,
        live: () -> Boolean,
    ): FixedDiagnosticReply? {
        if (!live()) return null
        return exchangeWithIdentity(binding, token, keys, live, PRODUCT_FIXED_DIAGNOSTIC_SUBPROTOCOL) { wire, ready, claimed ->
            if (!live() || claimed.routerId != offer.router || claimed.deviceId != offer.device ||
                claimed.identityHash != offer.principal) return@exchangeWithIdentity null
            if (!channelOffers(ready,"probe.start","probe.status",offer.wireTag())) return@exchangeWithIdentity null
            val request = ProductFixedDiagnosticWire.request(true,offer.scope(),requestId) ?: return@exchangeWithIdentity null
            if(!live())return@exchangeWithIdentity null
            wire.send(JSONObject(request))
            val reply = wire.readFrame().toString(Charsets.UTF_8)
            if(!live())return@exchangeWithIdentity null
            ProductFixedDiagnosticWire.receipt(reply,offer.scope(),requestId,Instant.now())
        }
    }

    fun queryProductStrictPreview(
        binding: Binding, token: Token, keys: DeviceKeys, req: ProductStrictPreviewRequest, mayContinue: () -> Boolean,
    ): ProductStrictPreviewResult {
        if (!req.valid()) throw LoginFailure(FailureLabel.PREVIEW_DENIED)
        return exchange(binding, token, keys, mayContinue, PRODUCT_STRICT_PREVIEW_SUBPROTOCOL) { wire, ready ->
            require(strictPreviewAdvertised(ready, PRODUCT_STRICT_PREVIEW_ACTION))
            val id = UUID.randomUUID().toString()
            wire.send(JSONObject().put("requestId", id).put("action", PRODUCT_STRICT_PREVIEW_ACTION)
                .put("inspect", JSONObject().put("target", req.target).put("choice", req.choice)
                    .put("expectedRevision", req.revision)))
            readProductStrictPreview(wire.receive(), id, req)
        }
    }

    fun queryProductStrictCatalog(
        binding: Binding, token: Token, keys: DeviceKeys, req: ProductStrictCatalogRequest, mayContinue: () -> Boolean,
    ): ProductStrictCatalogResult {
        if (!req.valid()) throw LoginFailure(FailureLabel.CATALOG_DENIED)
        return exchange(binding, token, keys, mayContinue, PRODUCT_STRICT_PREVIEW_SUBPROTOCOL) { wire, ready ->
            require(strictPreviewAdvertised(ready, PRODUCT_STRICT_CATALOG_ACTION))
            val id = UUID.randomUUID().toString()
            wire.send(JSONObject().put("requestId", id).put("action", PRODUCT_STRICT_CATALOG_ACTION)
                .put("catalog", JSONObject().put("target", req.target).put("expectedRevision", req.revision)))
            readProductStrictCatalog(wire.receive(), id, req)
        }
    }

    /**
     * One command per newly proved transport. A lost result is not retried.
     * confirmLocally is the calling activity's system-confirmation boundary,
     * not a claim of server-verified Android biometrics.
     */
    fun runProductStrictWrite(
        binding: Binding, token: Token, keys: DeviceKeys, command: ProductWriteCommand,
        mayContinue: () -> Boolean, confirmLocally: (ProductWriteChallenge) -> Boolean,
    ): ProductWriteReply {
        if (!command.valid()) throw LoginFailure(FailureLabel.MAINTENANCE_DENIED)
        return exchangeWithIdentity(binding, token, keys, mayContinue, PRODUCT_STRICT_WRITE_SUBPROTOCOL) { wire, ready, session ->
            require(channelOffers(ready,PRODUCT_STRICT_WRITE_CAPABILITY) && mayContinue())
            val id = UUID.randomUUID().toString()
            wire.send(JSONObject().put("requestId", id).put("command", command.packet()))
            val response = wire.receive()
            if (response.opt("status") == "unavailable") {
                return@exchangeWithIdentity readProductWriteResult(response, id, command, Instant.now())
            }
            val auth = readProductWriteChallenge(response, id, binding.routerId, session.identityHash,
                session.deviceId, command, Instant.now())
            if (command.step.requiresLocalConfirmation && (!mayContinue() || !confirmLocally(auth))) {
                throw LoginFailure(FailureLabel.CONFIRMATION_REFUSED)
            }
            if (!mayContinue() || !auth.expiresAt.isAfter(Instant.now())) {
                throw LoginFailure(FailureLabel.CONFIRMATION_EXPIRED)
            }
            val bytes = auth.signingBytes()
            val signed = try { keys.sign(bytes) } finally { bytes.fill(0) }
            try {
                if (!mayContinue() || !auth.expiresAt.isAfter(Instant.now())) {
                    throw LoginFailure(FailureLabel.CONFIRMATION_EXPIRED)
                }
                try {
                    wire.send(auth.proofPacket(id, signed))
                    readProductWriteResult(wire.receive(), id, command, Instant.now())
                } catch (_: Exception) {
                    ProductWriteReply.Unavailable
                }
            } finally { signed.fill(0) }
        }
    }

    private fun strictPreviewAdvertised(ready: JSONObject, expected: String): Boolean =
        channelOffers(ready, PRODUCT_STRICT_PREVIEW_ACTION, expected)

    fun revokeProductDevice(
        binding:Binding,token:Token,keys:DeviceKeys,actor:String,target:String,live:()->Boolean,
        confirm:(ProductRevokeChallenge)->Boolean,
    ):Boolean {
        check(fullDeviceId.matches(actor) && fullDeviceId.matches(target))
        return exchangeWithIdentity(binding,token,keys,live,PRODUCT_DEVICE_PROTOCOL) { wire,ready,identity ->
            require(identity.routerId==binding.routerId && identity.deviceId==actor &&
                channelOffers(ready,"device.revoke") && live())
            val request=UUID.randomUUID().toString()
            wire.send(JSONObject().put("requestId",request).put("action","device.revoke").put("deviceId",target))
            val challenge=readRevokeChallenge(wire.receive(),request,binding.routerId,actor,target,Instant.now())
            if (!live() || !confirm(challenge) || !live() || !challenge.expiresAt.isAfter(Instant.now()))
                return@exchangeWithIdentity false
            val statement=challenge.signingBytes()
            val signature=try { keys.sign(statement) } finally { statement.fill(0) }
            try {
                if (!live() || !challenge.expiresAt.isAfter(Instant.now())) return@exchangeWithIdentity false
                wire.send(JSONObject().put("requestId",request).put("challengeId",challenge.nonce)
                    .put("signature",signature.url64()))
                val result=wire.receive()
                require(result.keys().asSequence().toSet()==setOf("requestId","status") &&
                    result.opt("requestId")==request && result.opt("status")=="ok")
                true
            } finally { signature.fill(0) }
        }
    }

    fun manageProductInvite(
        binding: Binding, token: Token, keys: DeviceKeys, invite: ProductInvite, code: String?,
        live: () -> Boolean, elapsed: () -> Long,
        approve: (ProductRevokeChallenge, InviteCandidate?) -> Boolean,
    ): InviteResult? {
        check(invite.valid(Instant.now(), elapsed()))
        return exchangeWithIdentity(binding, token, keys, live, PRODUCT_DEVICE_PROTOCOL) { wire, ready, identity ->
            require(identity.routerId == binding.routerId && identity.deviceId == invite.actor &&
                channelOffers(ready, "device.revoke", PRODUCT_INVITE, PRODUCT_CONFIRM_INVITE) && live())
            val request = UUID.randomUUID().toString()
            wire.send(invite.requestFrame(request, code))
            val (challenge, candidate) = readInviteChallenge(readInviteJson(wire.readFrame()), request,
                binding.routerId, invite, code, Instant.now(), elapsed())
            fun valid() = live() && invite.valid(Instant.now(), elapsed()) && challenge.expiresAt.isAfter(Instant.now())
            if (!valid() || !approve(challenge, candidate) || !valid()) return@exchangeWithIdentity null
            val statement = challenge.signingBytes()
            val signature = try { keys.sign(statement) } finally { statement.fill(0) }
            try {
                if (!valid()) return@exchangeWithIdentity null
                wire.send(JSONObject().put("requestId", request).put("challengeId", challenge.nonce)
                    .put("signature", signature.url64()))
                val result = readInviteJson(wire.readFrame())
                if (candidate == null) InviteResult.Issued(readInviteReceipt(result, request, Instant.now(), elapsed()))
                else readInviteConfirmation(result, request, candidate)
            } finally { signature.fill(0) }
        }
    }

    fun queryTyped(
        binding: Binding, token: Token, keys: DeviceKeys, action: P2Capability, target: String,
        mayContinue: () -> Boolean,
        before: Long? = null,
    ): P2ReadSnapshot {
        return exchange(binding,token,keys,mayContinue,P2_READ_SUBPROTOCOL) { wire, ready ->
            val names = ready.getJSONArray("capabilities")
            val capabilities = availableP2Read(ready.getInt("protocolMajor"),ready.getInt("protocolMinor"),names)
            if (!capabilities.has(action)) throw LoginFailure(FailureLabel.READ_UNAVAILABLE)
            val grants = ProductGrants.fromAdvertised((0 until names.length()).map { names.getString(it) }.toSet())
            val id = UUID.randomUUID().toString()
            val details = grants.snapshotDetails && target == "catalog"
            require(before == null || details && action == P2Capability.OVERVIEW && before > 0)
            val evidence = grants.offersEvidence(action, target)
            val refs = grants.offersReferences(action, target)
            val query = requestP2Read(action, target, id, details, evidence, refs)
            if (before != null) query.put("before", before)
            if (!mayContinue()) throw LoginFailure(FailureLabel.READ_CANCELED)
            wire.send(query)
            readP2Snapshot(wire.receive(),action,id,Instant.now(),details,before,evidence,refs).copy(productGrants=grants)
        }
    }

    fun replacementNew(binding:Binding,token:Token,keys:DeviceKeys,previous:String,alias:String,live:()->Boolean):ReplacementReceipt {
        ProductRecoveryExchange.requireReplacementNew(previous,alias)
        return channel(binding,token,live,REPLACE_NEW){wire->
            ProductRecoveryExchange.replacementNew(binding,previous,alias,keys::publicKey,keys::sign,live,{ message -> wire.send(message) },{ wire.receive() })
        }
    }

    fun replacementOld(binding:Binding,token:Token,keys:DeviceKeys,operation:String,newDevice:String,code:String,live:()->Boolean) {
        ProductRecoveryExchange.requireReplacementOld(operation,newDevice,code)
        exchange(binding,token,keys,live,REPLACE_OLD){wire,ready->
            ProductRecoveryExchange.replacementOld(ready,operation,newDevice,code,{ message -> wire.send(message) },{ wire.receive() })
        }
    }

    fun recovery(
        binding:Binding,token:Token,keys:DeviceKeys,mode:RecoveryMode,code:String,alias:String,live:()->Boolean,
        factorMode: RecoveryFactorMode = RecoveryFactorMode.SEPARATE_SIGNER, factor:(FactorPrompt)->String,
    ):RecoveryReply {
        ProductRecoveryExchange.requireRecovery(mode, code, alias)
        val protocol = if (factorMode == RecoveryFactorMode.WEB_KEY) PRODUCT_RECOVER_WEB_KEY else RECOVER_DEVICE
        return channel(binding,token,live,protocol){wire->
            ProductRecoveryExchange.recovery(binding,mode,code,alias,factorMode,
                keys::publicKey,keys::sign,live,{ message -> wire.send(message) },{ wire.receive() },factor)
        }
    }

    fun watch(
        binding:Binding,token:Token,keys:DeviceKeys,topic:P2Capability,target:String,
        mayContinue:()->Boolean, heartbeat:()->Unit = {}, publish:(P2ReadSnapshot)->Unit,
    ):P2WatchStop {
        if(!privateObjectId.matches(target) || topic == P2Capability.POLICY)
            return P2WatchStop.UNSUPPORTED
        return exchange(binding,token,keys,mayContinue,P2_EVENT_SUBPROTOCOL) { wire,ready ->
            val negotiated=availableP2Read(ready.getInt("protocolMajor"),ready.getInt("protocolMinor"),ready.getJSONArray("capabilities"))
            if(!negotiated.has(P2Capability.EVENTS) || !negotiated.has(topic))return@exchange P2WatchStop.UNSUPPORTED
            val id=UUID.randomUUID().toString()
            val opened = System.nanoTime()
            wire.send(JSONObject().put("requestId",id).put("action",EVENT_SUBSCRIBE).put("topic",topic.wire).put("targetId",target))
            var life=P2ReadLifecycle()
            for(index in 0 until 40) {
                if(!mayContinue())return@exchange P2WatchStop.CANCELLED
                val raw=try { wire.receive() } catch (end:IOException) {
                    return@exchange watchEnd(end, life.cursor, TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - opened))
                }
                val event=readWatchMessage(raw,id,topic,Instant.now())
                val active=life.cursor
                if(active==null) {
                    if(event.kind!="snapshot" || event.sequence!=0L || event.snapshot==null)return@exchange P2WatchStop.RESYNC
                    life=life.replaceWithSnapshot(event.epoch,event.sequence,event.at)
                    if(!life.needsSnapshot && mayContinue())publish(event.snapshot)
                    continue
                }
                if(event.kind=="heartbeat") {
                    if(event.epoch!=active.epoch || event.sequence!=active.sequence || event.at<active.snapshotAt)
                        return@exchange P2WatchStop.RESYNC
                    if (mayContinue()) heartbeat()
                    continue
                }
                if(event.kind=="resync")return@exchange P2WatchStop.RESYNC
                val (next,decision)=life.afterEvent(event.epoch,event.sequence,event.at)
                if(decision==P2EventVerdict.RESYNC)return@exchange P2WatchStop.RESYNC
                life=next
                if(decision==P2EventVerdict.APPLY && mayContinue())publish(requireNotNull(event.snapshot))
            }
            P2WatchStop.RESYNC
        }
    }

    fun stageCredential(
        binding:Binding,token:Token,keys:DeviceKeys,target:String,secret:ByteArray,live:()->Boolean,
    ):StagedCredential {
        try {
            if(!privateObjectId.matches(target) ||
                secret.isEmpty() || secret.size>4096)throw LoginFailure(FailureLabel.STAGE_UNAVAILABLE)
            return exchange(binding,token,keys,live,P4_CREDENTIAL_STAGE){wire,ready->
                require(channelOffers(ready,P4_CREDENTIAL_CAP))
                val expiry = requestStageExpiry(true, channelOffers(ready, STAGE_EXPIRY_CAP))
                if(!live())throw CredentialStageIssue.CANCELLED.failure()
                val ref=UUID.randomUUID().toString()
                val query = JSONObject().put("requestId",ref).put("targetId",target)
                    .put("replaceOnly",java.util.Base64.getEncoder().encodeToString(secret))
                if (expiry) query.put("expiry",true)
                try {
                    if (!live()) throw CredentialStageIssue.CANCELLED.failure()
                    wire.send(query)
                } finally { query.remove("replaceOnly") }
                parseStagedCredential(wire.receiveP4CredentialReply(),ref,target,expiry)
            }
        }finally{secret.fill(0)}
    }

    fun stageApprovedFeed(
        binding:Binding,token:Token,keys:DeviceKeys,target:String,replacement:ByteArray?=null,live:()->Boolean,
    ):StagedFeedRefresh {
        if(!privateObjectId.matches(target))throw LoginFailure(FailureLabel.REFRESH_UNAVAILABLE)
        if (replacement != null && !validFeedSecret(replacement))
            throw CredentialStageIssue.INVALID_TOKEN.failure()
        return exchange(binding,token,keys,live,P3_FEED_STAGE){wire,ready->
            require(channelOffers(ready,P3_FEED_CAP))
            val expiry = requestStageExpiry(replacement != null, channelOffers(ready, STAGE_EXPIRY_CAP))
            val impacts = requestFeedImpacts(replacement != null, ready)
            if(!live())throw CredentialStageIssue.CANCELLED.failure()
            val id=UUID.randomUUID().toString()
            val query=JSONObject().put("requestId",id).put("targetId",target)
            if (expiry) query.put("expiry",true)
            if (impacts) query.put("impacts", true)
            if (replacement!=null) query.put("replaceOnly",java.util.Base64.getEncoder().encodeToString(replacement))
            try {
                if (!live()) throw CredentialStageIssue.CANCELLED.failure()
                wire.send(query)
            } finally { query.remove("replaceOnly") }
            val reply = when {
                replacement != null -> wire.receiveP4CredentialReply()
                else -> readFeedStageJson(wire.readFrame())
            }
            val stage=parseStagedFeedRefresh(reply,id,target,Instant.now(),expiry,impacts)
            if (replacement!=null && !stage.canReviewAt(Instant.now()))
                throw CredentialStageIssue.CHANGED.failure()
            stage
        }
    }

    fun maintenance(
        binding: Binding,token: Token,keys:DeviceKeys,request:P3Request,mayContinue:()->Boolean,
    ):P3Reply {
        return exchange(binding,token,keys,mayContinue,P3_SUBPROTOCOL) { wire,ready->
            require(channelOffers(ready,request.action.wire))
            val id=UUID.randomUUID().toString()
            if (!mayContinue()) throw LoginFailure(FailureLabel.MAINTENANCE_CANCELED)
            val packet=request.packet(id,keys,Instant.now())
            if (!mayContinue()) throw LoginFailure(FailureLabel.MAINTENANCE_CANCELED)
            wire.send(packet)
            val reply = when {
                request.action != P3Action.PREVIEW -> wire.receive()
                request.kind == P3Kind.REPLACE_CREDENTIAL -> wire.receiveP4CredentialReply()
                request.kind in inPlaceChainActions ||
                    request.kind in setOf(P3Kind.REFRESH_FEED, P3Kind.STRICT_CHECK) -> readMaintenanceJson(wire.readFrame())
                else -> wire.receive()
            }
            readMaintenance(reply,request,id,sha256(keys.publicKey()).hex(),Instant.now())
        }
    }

    fun pair(
        binding: Binding, token: Token, keys: DeviceKeys, invitation: String, alias: String,
        mayContinue: () -> Boolean, expected: SetupPairIntent? = null,
    ): PairReceipt {
        if (!validInvitation(invitation) || !validDeviceAlias(alias)) {
            throw LoginFailure(FailureLabel.INVITE_INVALID)
        }
        return channel(binding,token,mayContinue,P1_PAIR_SUBPROTOCOL) { wire ->
            val pub = keys.publicKey()
            val id = sha256(pub).hex()
            if (expected != null) require(expected.deviceId == id)
            wire.send(JSONObject().put("protocolMajor",1).put("protocolMinor",1).put("invitation",invitation)
                .put("publicKey",pub.url64()).put("alias",alias))
            val envelope = wire.receive()
            require(envelope.opt("routerId") == binding.routerId)
            val claim = P1Claim.parse(envelope.getJSONObject("claim"))
            claim.verify(invitation,id,alias,Instant.now())
            if (expected != null) require(expected.accepts(claim.deviceId, claim.scope))
            if (!mayContinue()) throw LoginFailure(FailureLabel.PAIR_CANCELED)
            val signed = claim.signatureInput()
            val proof = try { keys.sign(signed) } finally { signed.fill(0) }
            try {
                if (!mayContinue()) throw LoginFailure(FailureLabel.PAIR_CANCELED)
                wire.send(JSONObject().put("signature", proof.url64()))
                claim.waitingReceipt(wire.receive(), Instant.now())
            } finally { proof.fill(0) }
        }
    }

    internal fun <T> exchange(
        binding: Binding, token: Token, keys: DeviceKeys, mayContinue: () -> Boolean, subprotocol: String?,
        use: (TlsStream, JSONObject) -> T,
    ): T = exchangeWithIdentity(binding, token, keys, mayContinue, subprotocol) { wire, ready, _ -> use(wire, ready) }

    private fun <T> exchangeWithIdentity(
        binding: Binding, token: Token, keys: DeviceKeys, mayContinue: () -> Boolean, subprotocol: String?,
        use: (TlsStream, JSONObject, Challenge) -> T,
    ): T {
        val attempt = observeIdentity(binding)
        try {
            return channel(binding, token, mayContinue, subprotocol) { wire ->
                val (ready, identity) = ProductRecoveryExchange.identity(binding, keys::publicKey, keys::sign,
                    { message -> wire.send(message) }, { wire.receive() }, attempt)
                use(wire, ready, identity)
            }
        } catch (failure: LoginFailure) {
            attempt?.accessFailure(failure)
            throw failure
        }
    }

    private fun <T> channel(
        binding: Binding, token: Token, mayContinue: () -> Boolean, subprotocol: String?, use: (TlsStream) -> T,
    ): T {
        if (!mayContinue()) throw LoginFailure(FailureLabel.SESSION_CANCELED)
        var stage = FailureLabel.SECURE_CHANNEL
        val trust = PinTrust(binding.pin)
        val askedProtocol = productWireProtocol(subprotocol)
        val p=SocketPipe(askedProtocol,subprotocol in setOf(RECOVER_DEVICE, PRODUCT_RECOVER_WEB_KEY,
            PRODUCT_STRICT_WRITE_SUBPROTOCOL, PRODUCT_DEVICE_PROTOCOL))
        val address=binding.resource.toString().replaceFirst("https://","wss://")
        val req=Request.Builder().url(address)
        req.header("Sec-WebSocket-Protocol", askedProtocol)
        val request=token.authorize(req).build()
        val ws=http.newWebSocket(request,p)
        socket=ws
        try {
            // Recheck after publishing the socket so onStop cannot miss cancellation.
            if (!mayContinue()) throw LoginFailure(FailureLabel.SESSION_CANCELED)
            p.await()
            val ssl=SSLContext.getInstance("TLSv1.3")
            ssl.init(null,arrayOf(trust),SecureRandom())
            val engine=ssl.createSSLEngine(binding.origin.host,443)
            engine.useClientMode=true
            engine.enabledProtocols=arrayOf("TLSv1.3")
            val wire=TlsStream(engine,p::next) { b -> if (!ws.send(b.toByteString())) throw IOException("WSS write failed") }
            wire.start()
            stage=exchangeStage(subprotocol)
            if (!mayContinue()) throw LoginFailure(FailureLabel.SESSION_CANCELED)
            val result = use(wire)
            if (!mayContinue()) throw LoginFailure(FailureLabel.SESSION_CANCELED)
            return result
        } catch (e: LoginFailure) {
            throw e
        } catch (e: Exception) {
            throw channelFailure(stage, e, trust.rejected)
        } finally {
            ws.cancel()
            socket=null
        }
    }

    private fun exchangeStage(subprotocol: String?) = when (subprotocol) {
        P1_PAIR_SUBPROTOCOL -> FailureLabel.PAIRING
        P2_EVENT_SUBPROTOCOL -> FailureLabel.EVENTS
        P3_SUBPROTOCOL -> FailureLabel.MAINTENANCE
        P3_FEED_STAGE -> FailureLabel.FEED_CANDIDATE
        P4_CREDENTIAL_STAGE -> FailureLabel.CREDENTIAL_STAGE
        PRODUCT_STRICT_PREVIEW_SUBPROTOCOL -> FailureLabel.STRICT_PREVIEW
        PRODUCT_STRICT_WRITE_SUBPROTOCOL -> FailureLabel.STRICT_WRITE
        PRODUCT_FIXED_DIAGNOSTIC_SUBPROTOCOL -> FailureLabel.DIAGNOSTICS
        REPLACE_NEW, REPLACE_OLD -> FailureLabel.REPLACEMENT
        RECOVER_DEVICE, PRODUCT_RECOVER_WEB_KEY -> FailureLabel.RECOVERY
        PRODUCT_DEVICE_PROTOCOL -> FailureLabel.DEVICE_MANAGEMENT
        else -> FailureLabel.READ
    }

    internal fun TlsStream.send(v: JSONObject) {
        val frame=v.toString().toByteArray(Charsets.UTF_8)
        try{writeFrame(frame)}finally{frame.fill(0)}
    }
    private fun TlsStream.receiveP4CredentialReply(): JSONObject = readP4CredentialJson(readFrame())

    internal fun TlsStream.receive(): JSONObject {
        val chars=Charsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT)
            .onUnmappableCharacter(CodingErrorAction.REPORT).decode(ByteBuffer.wrap(readFrame()))
        return JSONObject(chars.toString())
    }
}
