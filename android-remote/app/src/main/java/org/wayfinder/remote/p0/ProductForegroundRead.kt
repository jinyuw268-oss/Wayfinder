package org.wayfinder.remote.p0

/**
 * A foreground transition requests one signed read, even if an interrupted
 * operation has not yet released the worker. Main thread only. No credential,
 * operation or retry timer survives the transition.
 */
internal class ProductForegroundRead {
    private var requested: ProductIdentityScope? = null
    val pending get() = requested != null

    fun request(owner: ProductIdentityScope) { requested = owner }

    fun take(current: ProductIdentityScope?, busy: Boolean): Boolean {
        val owner = requested ?: return false
        val same = owner.matches(current)
        if (same && busy) return false
        cancel()
        return same
    }

    fun cancel() { requested = null }
}

/** A confirmed revocation of another phone needs a fresh list, even without invite rights. */
internal fun refreshAfterRevocation(confirmed: Boolean?, self: Boolean) = confirmed == true && !self
