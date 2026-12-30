package org.wayfinder.remote.p0

import java.io.DataInputStream
import java.io.DataOutputStream
import java.time.Instant

// An observed preview can still be followed by an already-dispatched trial.
internal fun coldReceiptIsTerminal(phase: String?): Boolean =
    phase in setOf("confirmed", "rolledBack", "expired", "conflict")

internal sealed interface ProtectedReceiptHandle {
    val savedAt: Instant
    fun live(now: Instant) = savedAt.isAfter(Instant.EPOCH) && !now.isBefore(savedAt) &&
        now.isBefore(savedAt.plusSeconds(24 * 60 * 60))
    fun encode(out: DataOutputStream)
}

/** Encrypted by the local vault. Contains no labels, tokens, keys or write lease. */
internal class ProductReceiptHandle private constructor(
    val command: ProductWriteCommand, override val savedAt: Instant,
) : ProtectedReceiptHandle {
    override fun encode(out: DataOutputStream) {
        out.writeLong(savedAt.toEpochMilli())
        out.writeUTF(command.target)
        out.writeUTF(command.choice)
        out.writeLong(command.expectedRevision)
        out.writeUTF(command.operationId)
        out.writeUTF(command.digest)
    }

    override fun toString() = "[private read-only operation receipt]"

    companion object {
        fun from(preview: ProductWriteReply.Preview, now: Instant): ProductReceiptHandle? {
            if (!preview.expiresAt.isAfter(now)) return null
            val cmd = ProductWriteCommand(ProductWriteStep.STATUS, preview.target, preview.after, preview.revision,
                preview.operationId, preview.digest)
            return if (cmd.valid() && now.isAfter(Instant.EPOCH)) ProductReceiptHandle(cmd, now) else null
        }

        fun parse(input: DataInputStream, now: Instant): ProductReceiptHandle? {
            val savedAt = Instant.ofEpochMilli(input.readLong())
            val cmd = ProductWriteCommand(ProductWriteStep.STATUS, input.readUTF(), input.readUTF(),
                input.readLong(), input.readUTF(), input.readUTF())
            if (input.read() != -1 || !cmd.valid()) return null
            return ProductReceiptHandle(cmd, savedAt).takeIf { it.live(now) }
        }
    }
}

/** The only request a recreated screen may construct from a stored maintenance reference. */
internal class MaintenanceReceiptHandle private constructor(
    private val ref: P3Reference, override val savedAt: Instant,
) : ProtectedReceiptHandle {
    override fun encode(out: DataOutputStream) {
        out.writeLong(savedAt.toEpochMilli())
        out.writeUTF(ref.id)
        out.writeUTF(ref.digest)
    }

    fun query(grants: ProductGrants, current: () -> Boolean, now: () -> Instant,
        read: (P3Request) -> P3Reply): P3Outcome? {
        if (!grants.maintenance || !current() || !live(now())) return null
        val result = read(P3Request(P3Action.STATUS, ref = ref))
        if (!current() || !live(now()) || result.error != null || result.plan != null) return null
        return result.outcome?.takeIf { it.id == ref.id }
    }

    override fun toString() = "[private maintenance receipt]"

    companion object {
        fun from(request: P3Request, now: Instant): MaintenanceReceiptHandle? {
            val plan = request.plan ?: return null
            if (request.action != P3Action.APPLY || plan.ref != request.ref || !plan.expires.isAfter(now) ||
                !plan.ref.valid() || !now.isAfter(Instant.EPOCH)) return null
            return MaintenanceReceiptHandle(plan.ref, now)
        }

        fun parse(input: DataInputStream, now: Instant): MaintenanceReceiptHandle? {
            val savedAt = Instant.ofEpochMilli(input.readLong())
            val ref = P3Reference(input.readUTF(), input.readUTF())
            if (input.read() != -1 || !ref.valid()) return null
            return MaintenanceReceiptHandle(ref, savedAt).takeIf { it.live(now) }
        }
    }
}
