package org.wayfinder.remote.p0

/**
 * The router ends every event stream after a short window, and the next one starts with a complete
 * snapshot. This decides whether to open the next stream or to stop and show why.
 */
internal class ProductWatchRetry {
    private var failed = 0

    /** Delay before the next stream, or null when the watch has to stop. */
    fun next(delivered: Boolean, failure: LoginFailure?): Long? {
        if (delivered) failed = 0
        when (failure?.kind) {
            null, FailureKind.NETWORK, FailureKind.SERVICE_UNAVAILABLE, FailureKind.OTHER -> {}
            else -> return null
        }
        return if (delivered) 500L else DELAYS.getOrNull(failed++)
    }

    private companion object {
        val DELAYS = longArrayOf(1_000, 2_000, 5_000, 10_000, 15_000)
    }
}

/** A refusal of the sign-in, the phone or the router. Pages read before it are no longer shown. */
internal fun watchRefused(failure: LoginFailure?): Boolean = sessionRefused(failure) || failure?.kind == FailureKind.DENIED

internal fun watchCapabilityChanged(stop: P2WatchStop, failure: LoginFailure?): Boolean =
    stop == P2WatchStop.UNSUPPORTED || failure?.kind == FailureKind.UNSUPPORTED || failure?.kind == FailureKind.VERSION

internal fun interruptedWatch(stop: P2WatchStop, delivered: Boolean, failure: LoginFailure?, wait: Long?): Boolean =
    stop != P2WatchStop.WINDOW_COMPLETE || !delivered || failure != null || wait == null

internal enum class ProductReadGap { RECHECKING, DISCONNECTED }

internal fun productReadGap(vararg gaps: ProductReadGap?) = when {
    ProductReadGap.DISCONNECTED in gaps -> ProductReadGap.DISCONNECTED
    ProductReadGap.RECHECKING in gaps -> ProductReadGap.RECHECKING
    else -> null
}

internal fun readGap(failure: Throwable?): ProductReadGap? = when ((failure as? LoginFailure)?.kind) {
    FailureKind.NETWORK -> ProductReadGap.DISCONNECTED
    FailureKind.SERVICE_UNAVAILABLE -> ProductReadGap.RECHECKING
    else -> null
}

/** Preserve only current, authorized display data. Actions and other phones never enter the historical projection. */
internal fun historicalViews(
    pages: Map<P2Capability, P2ReadSnapshot>, proof: ProductAuthorityLease?, elapsed: Long, now: java.time.Instant,
): Map<P2Capability, P2ReadSnapshot> {
    if (proof?.valid(elapsed) != true) return emptyMap()
    return pages.filter { (action, packet) ->
        packet.action == action && proof.capabilities.has(action) && packet.productGrants == proof.grants &&
            packet.at <= now && packet.at >= now.minusSeconds(300)
    }.mapValues { (_, packet) ->
        packet.copy(productGrants = ProductGrants(), details = ProductSnapshotDetails(),
            rows = packet.rows.map { row ->
                row.copy(state = "unknown", guardHealthy = null, latencyMs = null,
                    details = ProductRowDetails(kind = row.details.kind, hops = row.details.hops, homeAlias = row.details.homeAlias))
            })
    }
}

/** Keep the historical page while a new verified read is pending. An earlier renewal cannot settle a later gap. */
internal class ProductWatchGaps private constructor(private val gaps: Map<P2Capability, Gap>) {
    constructor() : this(emptyMap())
    private class Gap(val previous: P2ReadSnapshot?, val reason: ProductReadGap)
    val pending get() = gaps.isNotEmpty()
    val reason get() = when {
        gaps.values.any { it.reason == ProductReadGap.DISCONNECTED } -> ProductReadGap.DISCONNECTED
        pending -> ProductReadGap.RECHECKING
        else -> null
    }

    fun interrupt(topic: P2Capability, previous: P2ReadSnapshot?,
        reason: ProductReadGap = ProductReadGap.DISCONNECTED) =
        ProductWatchGaps(gaps + (topic to Gap(previous, reason)))

    fun failed(
        failure: Throwable?, topics: Collection<P2Capability>, pages: Map<P2Capability, P2ReadSnapshot>,
        proof: ProductAuthorityLease?, elapsed: Long, sameBinding: Boolean,
    ): ProductWatchGaps? {
        val reason = readGap(failure) ?: return null
        if (!sameBinding || proof?.valid(elapsed) != true || topics.isEmpty() ||
            topics.any { !proof.capabilities.has(it) }) return null
        return topics.fold(this) { prior, action -> prior.interrupt(action, pages[action], reason) }
    }

    // A denied re-read releases the old page but does not count as a successful replacement.
    fun forgetPages(topics: Set<P2Capability>) = if (topics.isEmpty() || !pending) this else
        ProductWatchGaps(gaps.mapValues { (topic, gap) -> if (topic in topics) Gap(null, gap.reason) else gap })

    fun refreshed(
        pages: Map<P2Capability, P2ReadSnapshot>, authority: ProductAuthorityLease?, elapsed: Long,
        started: ProductWatchGaps = this,
    ): ProductWatchGaps {
        if (!pending || authority?.valid(elapsed) != true) return this
        return ProductWatchGaps(gaps.filterNot { (topic, gap) ->
            val next = pages[topic] ?: return@filterNot false
            val old = gap.previous
            started.gaps[topic] === gap && authority.capabilities.has(topic) && next.action == topic &&
                next.productGrants == authority.grants && (old == null ||
                (old !== next && next.revision >= old.revision && next.at >= old.at))
        })
    }
}
