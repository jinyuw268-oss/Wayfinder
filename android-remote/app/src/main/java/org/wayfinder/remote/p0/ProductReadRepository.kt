package org.wayfinder.remote.p0

/** An authenticated batch is returned only to the foreground owner that requested it. */
internal class ProductReadBatch(
    val authority: ProductAuthorityLease,
    val pages: Map<P2Capability, P2ReadSnapshot>,
    val failures: Map<P2Capability, Throwable> = emptyMap(),
)

/** All calls are synchronous on the owning serial worker. No view or shared mutable cache is retained. */
internal class ProductReadRepository(
    private val current: () -> Boolean,
    private val elapsed: () -> Long,
    private val inspect: (() -> Boolean) -> ProductAuthorityLease,
    private val fetch: (P2Capability, Long?, () -> Boolean) -> P2ReadSnapshot,
) {
    private fun active(proof: ProductAuthorityLease) = current() && proof.valid(elapsed())

    private fun verify(): ProductAuthorityLease {
        check(current())
        return inspect(current).also { check(active(it)) }
    }

    fun page(proof: ProductAuthorityLease, action: P2Capability, before: Long? = null): P2ReadSnapshot {
        require(action != P2Capability.P0_SNAPSHOT && action != P2Capability.EVENTS && proof.capabilities.has(action))
        require(before == null || action == P2Capability.OVERVIEW && proof.grants.snapshotDetails && before > 0)
        fun live() = active(proof)
        check(live())
        val packet = fetch(action, before, ::live)
        check(live())
        if (packet.action != action || packet.productGrants != proof.grants)
            throw LoginFailure(FailureLabel.SCOPE_CHANGED, FailureKind.UNSUPPORTED)
        return packet
    }

    fun home(proof: ProductAuthorityLease) = readProductHome(proof, elapsed, current) { page(proof, it) }

    fun recheck(phones: Boolean, pairing: Boolean): ProductReadBatch {
        val proof = verify()
        val summary = P2Capability.OVERVIEW
        // Approval may grant less than the invitation requested. Check the new grant before each read.
        val pages = when {
            phones && proof.capabilities.has(summary) -> mapOf(summary to page(proof, summary))
            pairing && productHomeCatalogs.any(proof.capabilities::has) -> home(proof)
            else -> emptyMap()
        }
        return ProductReadBatch(proof, pages)
    }

    fun renew(
        previous: ProductAuthorityLease, loaded: Collection<P2Capability>,
        extend: (ProductAuthorityLease) -> Unit,
    ): ProductReadBatch {
        check(active(previous))
        val proof = verify()
        check(active(previous))
        // Only the same grant may extend in-flight work. Changed grants replace the whole projection.
        if (previous.sameAuthority(proof)) extend(proof)
        val pages = linkedMapOf<P2Capability, P2ReadSnapshot>()
        val failures = linkedMapOf<P2Capability, Throwable>()
        for (action in loaded.distinct().filter(proof.capabilities::has)) {
            check(active(proof))
            try {
                pages[action] = page(proof, action)
            } catch (failure: Exception) {
                if (!active(proof) || sessionRefused(failure) || (failure as? LoginFailure)?.kind in
                    setOf(FailureKind.DENIED, FailureKind.UNSUPPORTED, FailureKind.VERSION)) throw failure
                failures[action] = failure
            }
        }
        check(active(proof))
        return ProductReadBatch(proof, pages, failures)
    }
}
