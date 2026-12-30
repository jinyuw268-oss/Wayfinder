package org.wayfinder.remote.p0

import java.time.Instant

internal enum class P2Capability(val wire: String) {
    P0_SNAPSHOT("snapshot.get"),
    OVERVIEW("overview.get"),
    HEALTH("health.get"),
    POLICY("policy.summary"),
    PROXIES("proxies.list"),
    STRICT("strict.list"),
    SUBSCRIPTIONS("subscription.list"),
    EVENTS("events.subscribe"),
}

internal class P2Capabilities private constructor(private val actions: Set<P2Capability>) {
    fun has(action: P2Capability) = action in actions
    override fun equals(other: Any?) = other is P2Capabilities && other.actions == actions
    override fun hashCode() = actions.hashCode()

    companion object {
        fun from(major: Int, minor: Int, names: List<String>): P2Capabilities {
            if (major != 1 || minor < 0 || names.size > 32 || names.size != names.toSet().size) {
                return P2Capabilities(emptySet())
            }
            val allowed = if (minor == 0) listOf(P2Capability.P0_SNAPSHOT) else P2Capability.entries
            return P2Capabilities(allowed.filter {
                it.wire in names && (it != P2Capability.POLICY || "snapshot.details" in names)
            }.toSet())
        }
    }
}

internal data class P2Cursor(val epoch: String, val sequence: Long, val snapshotAt: Instant)
internal enum class P2EventVerdict { APPLY, IGNORE, RESYNC }

internal data class P2ReadLifecycle(
    val cursor: P2Cursor? = null,
    val needsSnapshot: Boolean = true,
    val previousSnapshotAt: Instant? = null,
) {
    fun replaceWithSnapshot(epoch: String, sequence: Long, at: Instant): P2ReadLifecycle {
        if (!epoch.matches(Regex("^[A-Za-z0-9_-]{16,64}$")) || sequence < 0 || sequence == Long.MAX_VALUE) return this
        val old = cursor
        if (old != null && old.epoch == epoch && (sequence < old.sequence || at < old.snapshotAt)) return this
        return P2ReadLifecycle(P2Cursor(epoch, sequence, at), false, at)
    }

    fun afterEvent(epoch: String, sequence: Long, at: Instant): Pair<P2ReadLifecycle, P2EventVerdict> {
        val old = cursor ?: return this to P2EventVerdict.RESYNC
        if (epoch != old.epoch) return disconnected() to P2EventVerdict.RESYNC
        if (sequence <= old.sequence) return this to P2EventVerdict.IGNORE
        if (needsSnapshot || at < old.snapshotAt || sequence != old.sequence + 1 || sequence == Long.MAX_VALUE) {
            return copy(needsSnapshot = true) to P2EventVerdict.RESYNC
        }
        return copy(cursor = P2Cursor(epoch, sequence, at), previousSnapshotAt = at) to P2EventVerdict.APPLY
    }

    fun disconnected() = P2ReadLifecycle(previousSnapshotAt = previousSnapshotAt)
    fun revoked() = P2ReadLifecycle()
}
