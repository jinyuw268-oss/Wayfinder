package org.wayfinder.remote.p0.ui.v1

import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.PRODUCT_OBSERVATION_SECONDS
import org.wayfinder.remote.p0.ProductKernel
import org.wayfinder.remote.p0.currentGuards
import org.wayfinder.remote.p0.currentKernel
import org.wayfinder.remote.p0.productObservationFresh
import java.time.Instant

/** Mapped from actual device authorization, never from OAuth login alone. */
internal enum class WfV1Access {
    UNBOUND, PENDING_APPROVAL, NEEDS_SIGN_IN, NEEDS_DEVICE_CHECK, AUTHORIZED, LOCKED, FROZEN, REVOKED,
    SESSION_EXPIRED,
}

internal enum class WfV1Evidence {
    VERIFIED, BLOCKED, PAUSED, GUARD_ONLY, AVAILABLE, UNAVAILABLE, UNVERIFIED,
    EXIT_UNVERIFIED, REFRESHED, REFRESHED_EARLIER, REFRESH_FAILED, UNKNOWN,
}
internal enum class WfV1Filter { ALL, VERIFIED, ATTENTION }

/** Historical only: no snapshot (or a future clock) reports no verified sync. */
internal fun wfV1LastSync(snapshots: Collection<P2ReadSnapshot>, now: Instant): Instant? =
    snapshots.asSequence().map { it.at }.filterNot { it.isAfter(now) }.maxOrNull()

internal fun wfV1Current(
    snapshot: P2ReadSnapshot?,
    expected: P2Capability,
    connected: Boolean,
    now: Instant,
): P2ReadSnapshot? = snapshot?.takeIf {
    connected && it.action == expected && !it.at.isAfter(now.plusSeconds(10)) &&
        !it.at.isBefore(now.minusSeconds(300))
}

internal fun wfV1SingleSubscription(snapshot: P2ReadSnapshot?, offered: Boolean, now: Instant): P2Row? =
    wfV1Current(snapshot, P2Capability.SUBSCRIPTIONS, offered, now)?.rows?.singleOrNull()

@androidx.annotation.StringRes
internal fun terminalOnlineLabel(row: P2Row, live: Boolean) = when (row.details.online.takeIf { live }) {
    true -> R.string.wf_v1_online_yes
    false -> R.string.wf_v1_online_no
    null -> R.string.wf_v1_online
}

/** Presence of a cached health packet is not a current capability grant. */
internal fun wfV1HealthSnapshot(
    snapshot: P2ReadSnapshot?, connected: Boolean, healthReadOffered: Boolean, now: Instant,
): P2ReadSnapshot? = wfV1Current(snapshot, P2Capability.HEALTH, connected && healthReadOffered, now)

internal fun wfV1PolicySnapshot(
    snapshot: P2ReadSnapshot?, connected: Boolean, policyOffered: Boolean, now: Instant,
): P2ReadSnapshot? = wfV1Current(snapshot, P2Capability.POLICY, connected && policyOffered, now)
    ?.takeIf { it.productGrants.snapshotDetails }

internal fun wfV1RouteSnapshot(
    snapshot: P2ReadSnapshot?, connected: Boolean, readOffered: Boolean, now: Instant,
): P2ReadSnapshot? = wfV1Current(snapshot, P2Capability.PROXIES, connected && readOffered, now)

private const val passiveRouteLifetimeSeconds = 120L

/** The service caches the selected node’s latency. Use its own timestamp
 * to determine freshness independently of the containing response. */
internal fun wfV1PassiveLatency(row: P2Row, snapshotAt: Instant, now: Instant): Long? {
    val stamp = wfV1PassiveLatencyStamp(row, snapshotAt) ?: return null
    return row.latencyMs?.takeIf {
        !stamp.isAfter(now) && !stamp.isBefore(now.minusSeconds(passiveRouteLifetimeSeconds))
    }
}

private fun wfV1PassiveLatencyStamp(row: P2Row, snapshotAt: Instant): Instant? =
    row.lastChecked?.takeIf { stamp ->
        // A passive route row deliberately has no authority to report health.
        row.state == "unknown" && row.latencyMs?.let { it in 1L..120000L } == true &&
            !stamp.isAfter(snapshotAt) && !stamp.isBefore(snapshotAt.minusSeconds(passiveRouteLifetimeSeconds))
    }

/** A newer packet must not restart the lifetime of its cached route sample. */
internal fun wfV1ViewExpiries(snapshots: Collection<P2ReadSnapshot>, now: Instant): List<Instant> =
    snapshots.flatMap { packet ->
        val standard = (listOf(packet.at) + packet.rows.mapNotNull { it.lastChecked })
            .map { it.plusSeconds(300).plusMillis(1) }
        val passive = if (packet.action == P2Capability.PROXIES)
            packet.rows.mapNotNull { wfV1PassiveLatencyStamp(it, packet.at) }
                .map { it.plusSeconds(passiveRouteLifetimeSeconds).plusMillis(1) }
        else emptyList()
        val live = packet.rows.flatMap { listOfNotNull(it.details.sampledAt,it.details.memorySampledAt) }
            .map { it.plusSeconds(60).plusMillis(1) }
        val evidence = when (packet.action) {
            P2Capability.OVERVIEW, P2Capability.HEALTH, P2Capability.STRICT, P2Capability.SUBSCRIPTIONS -> packet.rows
                .flatMap { listOfNotNull(it.lastChecked, it.details.verifiedAt, it.details.panel?.at) }
                .map { it.plusSeconds(PRODUCT_OBSERVATION_SECONDS).plusMillis(1) }
            else -> emptyList()
        }
        standard + passive + live + evidence
    }.filter { it.isAfter(now) }.distinct().sorted()

/** A Strict row only turns green when recent independent protection is confirmed. */
internal fun wfV1Evidence(
    row: P2Row, page: P2Capability, snapshotAt: Instant, now: Instant = snapshotAt, live: Boolean = true,
): WfV1Evidence {
    // A cached route latency never verifies the exit itself.
    if (page == P2Capability.PROXIES) return WfV1Evidence.EXIT_UNVERIFIED
    if (!live) return if (page == P2Capability.STRICT) WfV1Evidence.UNVERIFIED else WfV1Evidence.UNKNOWN
    // A stored success stays in history after its current-status window closes.
    if (page == P2Capability.SUBSCRIPTIONS) return when (row.state) {
        "ok" -> when {
            row.lastChecked == null || row.lastChecked > snapshotAt || snapshotAt > now -> WfV1Evidence.UNKNOWN
            productObservationFresh(row.lastChecked, snapshotAt, now) -> WfV1Evidence.REFRESHED
            else -> WfV1Evidence.REFRESHED_EARLIER
        }
        "stale" -> WfV1Evidence.REFRESHED_EARLIER
        "error" -> WfV1Evidence.REFRESH_FAILED
        else -> WfV1Evidence.UNKNOWN
    }
    if (page == P2Capability.STRICT) {
        if (row.currentGuards(snapshotAt, now)?.intact != true) return WfV1Evidence.UNVERIFIED
        return when (row.state) {
            "ready" -> if (row.details.failedHop == null &&
                productObservationFresh(row.details.verifiedAt, snapshotAt, now))
                WfV1Evidence.VERIFIED else WfV1Evidence.EXIT_UNVERIFIED
            "blocked" -> WfV1Evidence.BLOCKED
            "paused" -> WfV1Evidence.PAUSED
            "guardOnly" -> WfV1Evidence.GUARD_ONLY
            else -> WfV1Evidence.UNVERIFIED
        }
    }
    return when (row.currentKernel(snapshotAt, now)) {
        ProductKernel.AVAILABLE -> WfV1Evidence.AVAILABLE
        ProductKernel.UNAVAILABLE -> WfV1Evidence.UNAVAILABLE
        ProductKernel.UNKNOWN -> WfV1Evidence.UNKNOWN
    }
}

/** Only a terminal speaks of protection; other objects name what is unverified. */
internal fun wfV1EvidenceLabel(evidence: WfV1Evidence): Int = when (evidence) {
    WfV1Evidence.VERIFIED -> R.string.wf_v1_verified
    WfV1Evidence.BLOCKED -> R.string.wf_v1_blocked
    WfV1Evidence.PAUSED -> R.string.wf_v1_paused
    WfV1Evidence.GUARD_ONLY -> R.string.wf_v1_guard_only
    WfV1Evidence.AVAILABLE -> R.string.wf_v1_available
    WfV1Evidence.UNAVAILABLE -> R.string.wf_v1_unavailable
    WfV1Evidence.UNVERIFIED -> R.string.wf_v1_unverified
    WfV1Evidence.EXIT_UNVERIFIED -> R.string.wf_v1_exit_unverified
    WfV1Evidence.REFRESHED -> R.string.wf_v1_refreshed
    WfV1Evidence.REFRESHED_EARLIER -> R.string.wf_v1_refreshed_earlier
    WfV1Evidence.REFRESH_FAILED -> R.string.wf_v1_refresh_failed
    WfV1Evidence.UNKNOWN -> R.string.wf_v1_state_unknown
}

internal fun wfV1Filtered(
    rows: List<P2Row>, snapshotAt: Instant, filter: WfV1Filter, now: Instant = snapshotAt, live: Boolean = true,
): List<P2Row> =
    when (filter) {
        WfV1Filter.ALL -> rows
        WfV1Filter.VERIFIED -> rows.filter { wfV1Evidence(it, P2Capability.STRICT, snapshotAt, now, live) == WfV1Evidence.VERIFIED }
        WfV1Filter.ATTENTION -> rows.filter { wfV1Evidence(it, P2Capability.STRICT, snapshotAt, now, live) != WfV1Evidence.VERIFIED }
    }

/** Terminals with a verified exit and terminals read, or null without a current non-empty list. */
internal fun wfV1VerifiedCount(strict: P2ReadSnapshot?, now: Instant): Pair<Int, Int>? {
    if (strict == null || strict.rows.isEmpty()) return null
    return wfV1Filtered(strict.rows, strict.at, WfV1Filter.VERIFIED, now).size to strict.rows.size
}

internal enum class WfV1ListEmpty { OFFLINE, UNAVAILABLE, AWAITING_DATA, VERIFIED_EMPTY }

/** A missing capability is not the same as an authorized empty list or a failed observation. */
internal fun wfV1ListEmpty(
    current: P2ReadSnapshot?, disconnected: Boolean, readOffered: Boolean,
): WfV1ListEmpty? = when {
    disconnected -> WfV1ListEmpty.OFFLINE
    current != null -> if (current.rows.isEmpty()) WfV1ListEmpty.VERIFIED_EMPTY else null
    !readOffered -> WfV1ListEmpty.UNAVAILABLE
    else -> WfV1ListEmpty.AWAITING_DATA
}

internal enum class WfV1StatusMark { CHECK, BLOCK, PAUSE, SHIELD, MINUS, QUESTION }

/** Presentation only: never infer protection or availability from a color. */
internal fun wfV1StatusMark(evidence: WfV1Evidence): WfV1StatusMark = when (evidence) {
    WfV1Evidence.VERIFIED, WfV1Evidence.AVAILABLE, WfV1Evidence.REFRESHED -> WfV1StatusMark.CHECK
    WfV1Evidence.REFRESHED_EARLIER -> WfV1StatusMark.QUESTION
    WfV1Evidence.BLOCKED -> WfV1StatusMark.BLOCK
    WfV1Evidence.PAUSED -> WfV1StatusMark.PAUSE
    WfV1Evidence.GUARD_ONLY -> WfV1StatusMark.SHIELD
    WfV1Evidence.UNAVAILABLE, WfV1Evidence.REFRESH_FAILED -> WfV1StatusMark.MINUS
    WfV1Evidence.UNVERIFIED, WfV1Evidence.EXIT_UNVERIFIED, WfV1Evidence.UNKNOWN -> WfV1StatusMark.QUESTION
}

internal fun wfV1StackStatusMark(fontScale: Float) = fontScale >= 2f
