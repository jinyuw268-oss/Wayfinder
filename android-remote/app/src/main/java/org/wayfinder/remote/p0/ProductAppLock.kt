package org.wayfinder.remote.p0

/**
 * A local presentation/identity latch, not an authentication authority.
 * An unknown persisted value must never be treated as an unlocked workspace.
 */
internal class ProductAppLock(
    private val read: () -> Boolean,
    private val persist: (Boolean) -> Boolean,
) {
    fun locked(): Boolean = runCatching(read).getOrDefault(true)

    fun lock(): Boolean = write(true) && locked()

    fun unlock(systemCredentialVerified: Boolean): Boolean =
        systemCredentialVerified && write(false) && !locked()

    private fun write(value: Boolean): Boolean = runCatching { persist(value) }.getOrDefault(false)
}
