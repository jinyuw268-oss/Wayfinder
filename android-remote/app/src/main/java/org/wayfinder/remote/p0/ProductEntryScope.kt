package org.wayfinder.remote.p0

/** Opaque identities only. A delayed control from an older foreground cannot act on a new session. */
internal class ProductEntryScope(
    private val key: Any, private val identity: Any?, private val generation: Long,
) {
    fun current(key: Any, identity: Any?, generation: Long, active: Boolean) =
        active && this.key === key && this.identity === identity && this.generation == generation
}
