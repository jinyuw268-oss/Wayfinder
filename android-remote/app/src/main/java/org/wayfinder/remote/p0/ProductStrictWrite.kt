package org.wayfinder.remote.p0

import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.time.Instant
import java.util.Base64
import org.json.JSONObject

internal const val PRODUCT_STRICT_WRITE_SUBPROTOCOL = "wayfinder-strict-write-v1.1"
internal const val PRODUCT_STRICT_WRITE_CAPABILITY = "strict.write.approvedExit"

private val writeHex = Regex("[a-f0-9]{64}")
private val writeOperation = Regex("[A-Za-z0-9_-]{32}")
private val writeNonce = Regex("[A-Za-z0-9_-]{43}")
private val writePhases = setOf("preview", "preparing", "rollingBack", "awaitingConfirmation",
    "committing", "confirmed", "rolledBack", "needsLocal", "expired", "conflict")

internal enum class ProductWriteStep(val wire: String, val requiresLocalConfirmation: Boolean) {
    PREVIEW("strict.write.preview", false), TRIAL("strict.write.trial", true),
    STATUS("strict.write.status", false), CONFIRM("strict.write.confirm", true),
    ABORT("strict.write.abort", true),
}

internal data class ProductWriteCommand(
    val step: ProductWriteStep, val target: String, val choice: String, val expectedRevision: Long,
    val operationId: String = "", val digest: String = "", val idempotencyKey: String = "",
) {
    fun valid(): Boolean {
        if (target == "catalog" || !privateObjectId.matches(target) || !privateObjectId.matches(choice) ||
            expectedRevision <= 0) return false
        if (step == ProductWriteStep.PREVIEW) return operationId.isEmpty() && digest.isEmpty() && idempotencyKey.isEmpty()
        if (!writeOperation.matches(operationId) || !writeHex.matches(digest)) return false
        return if (step == ProductWriteStep.TRIAL) idempotencyKey.length >= 16 && privateObjectId.matches(idempotencyKey)
            else idempotencyKey.isEmpty()
    }

    fun packet(): JSONObject {
        require(valid())
        return JSONObject().put("step", step.wire).put("target", target).put("choice", choice)
            .put("expectedRevision", expectedRevision).apply {
                if (operationId.isNotEmpty()) put("operationId", operationId).put("digest", digest)
                if (idempotencyKey.isNotEmpty()) put("idempotencyKey", idempotencyKey)
            }
    }
}

internal class ProductWriteChallenge(
    private val id: String, private val router: String, private val principal: String,
    private val device: String, private val generation: Long, private val expiryMillis: Long,
    private val request: ProductWriteCommand,
) {
    val expiresAt: Instant get() = Instant.ofEpochMilli(expiryMillis)

    fun signingBytes(): ByteArray {
        val output = ByteArrayOutputStream()
        DataOutputStream(output).use { data ->
            data.write("wayfinder-product-strict-write-v1\u0000".toByteArray(Charsets.UTF_8))
            listOf(router, principal, device, generation.toString(), request.step.wire, request.target, request.choice,
                request.expectedRevision.toString(), request.operationId, request.digest, request.idempotencyKey,
                id, expiryMillis.toString()).forEach { field ->
                val bytes = field.toByteArray(Charsets.UTF_8)
                data.writeInt(bytes.size)
                data.write(bytes)
            }
        }
        return output.toByteArray()
    }

    fun proofPacket(requestId: String, signature: ByteArray): JSONObject {
        require(privateObjectId.matches(requestId) && signature.size in 8..80)
        return JSONObject().put("requestId", requestId).put("challengeId", id).put("signature", signature.url64())
    }

    override fun toString() = "[private write challenge]"
}

internal sealed interface ProductWriteReply {
    data object Unavailable : ProductWriteReply
    data class Preview(
        val operationId: String, val digest: String, val target: String, val before: String,
        val after: String, val revision: Long, val hops: Int, val expiresAt: Instant,
    ) : ProductWriteReply {
        fun agreesWith(impact: ProductStrictPreviewResult) = target == impact.target && before == impact.before &&
            after == impact.after && revision == impact.revision && hops == impact.requiredHops
    }
    data class Receipt(val operationId: String, val phase: String, val at: Instant, val confirmBy: Instant?) : ProductWriteReply
}

internal fun readProductWriteChallenge(
    frame: JSONObject, requestId: String, router: String, principal: String, device: String,
    request: ProductWriteCommand, now: Instant,
): ProductWriteChallenge {
    require(frame.writeKeys() == setOf("requestId", "challenge") && frame.opt("requestId") == requestId &&
        privateObjectId.matches(requestId) && privateObjectId.matches(router) &&
        writeHex.matches(device) && writeHex.matches(principal) && request.valid())
    val body = frame.getJSONObject("challenge")
    require(body.writeKeys() == setOf("id", "routerId", "principalDigest", "deviceId", "generation", "expiresUnixMs", "command"))
    require(body.opt("routerId") == router && body.opt("principalDigest") == principal && body.opt("deviceId") == device)
    val expected = request.packet()
    val command = body.getJSONObject("command")
    require(command.writeKeys() == expected.writeKeys() && expected.writeKeys().all { field ->
        if (field == "expectedRevision") command.writeNumber(field) == request.expectedRevision
        else command.opt(field) == expected.opt(field)
    })
    val nonce = body.writeText("id")
    require(writeNonce.matches(nonce) && Base64.getUrlDecoder().decode(nonce).let {
        it.size == 32 && Base64.getUrlEncoder().withoutPadding().encodeToString(it) == nonce
    })
    val expiryMillis = body.writeNumber("expiresUnixMs")
    val expiry = Instant.ofEpochMilli(expiryMillis)
    val generation = body.writeNumber("generation")
    require(generation > 0 && expiry.isAfter(now) && !expiry.isAfter(now.plusSeconds(25)))
    return ProductWriteChallenge(nonce, router, principal, device, generation, expiryMillis, request)
}

internal fun readProductWriteResult(
    frame: JSONObject, requestId: String, request: ProductWriteCommand, now: Instant,
): ProductWriteReply {
    require(request.valid() && privateObjectId.matches(requestId) && frame.opt("requestId") == requestId)
    if (frame.opt("status") == "unavailable") {
        require(frame.writeKeys() == setOf("requestId", "status"))
        return ProductWriteReply.Unavailable
    }
    require(frame.opt("status") == "ok" && frame.writeKeys() == setOf("requestId", "status", "result"))
    val result = frame.getJSONObject("result")
    return if (request.step == ProductWriteStep.PREVIEW) {
        require(result.writeKeys() == setOf("preview"))
        val row = result.getJSONObject("preview")
        require(row.writeKeys() == setOf("operationId", "digest", "target", "before", "after", "revision", "requiredHops", "expiresUnixMs"))
        val operation = row.writeText("operationId")
        val digest = row.writeText("digest")
        val before = row.writeText("before")
        val hops = row.writeNumber("requiredHops")
        val expires = Instant.ofEpochMilli(row.writeNumber("expiresUnixMs"))
        require(writeOperation.matches(operation) && writeHex.matches(digest) &&
            row.opt("target") == request.target && row.opt("after") == request.choice &&
            privateObjectId.matches(before) && before != request.choice && row.writeNumber("revision") == request.expectedRevision &&
            hops in 1L..2L && expires.isAfter(now) && !expires.isAfter(now.plusSeconds(125)))
        ProductWriteReply.Preview(operation, digest, request.target, before, request.choice, request.expectedRevision, hops.toInt(), expires)
    } else {
        require(result.writeKeys() == setOf("receipt"))
        val row = result.getJSONObject("receipt")
        val keys = setOf("operationId", "phase", "atUnixMs")
        val phase = row.writeText("phase")
        val at = Instant.ofEpochMilli(row.writeNumber("atUnixMs"))
        require(row.writeKeys() == if (phase == "awaitingConfirmation") keys + "confirmByUnixMs" else keys)
        val deadline = if (phase == "awaitingConfirmation") Instant.ofEpochMilli(row.writeNumber("confirmByUnixMs")) else null
        require(row.opt("operationId") == request.operationId && phase in writePhases && at.isAfter(Instant.EPOCH) &&
            !at.isAfter(now.plusSeconds(25)) && (deadline == null || deadline.isAfter(at) && !deadline.isAfter(at.plusSeconds(62))))
        ProductWriteReply.Receipt(request.operationId, phase, at, deadline)
    }
}

private fun JSONObject.writeText(key: String): String = opt(key) as? String ?: error("invalid strict write text")
private fun JSONObject.writeKeys(): Set<String> = keys().asSequence().toSet()
private fun JSONObject.writeNumber(key: String): Long = when (val value = opt(key)) {
    is Int -> value.toLong()
    is Long -> value
    else -> error("invalid strict write number")
}
