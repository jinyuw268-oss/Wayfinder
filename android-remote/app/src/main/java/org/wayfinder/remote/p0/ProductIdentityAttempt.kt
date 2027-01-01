package org.wayfinder.remote.p0

/** Only local markers. A new login, foreground or workspace invalidates an outstanding reply. */
internal class ProductIdentityScope(
    private val session: Any,
    private val display: Any,
    private val epoch: Long,
    private val foreground: Long,
) {
    fun matches(other: ProductIdentityScope?): Boolean = other != null &&
        session === other.session && display === other.display &&
        epoch == other.epoch && foreground == other.foreground
}

/** One authenticated attempt. An operation error about some other phone never passes this boundary. */
internal class ProductIdentityAttempt(
    private val started: ProductIdentityScope,
    private val post: (() -> Unit) -> Unit,
    private val current: () -> ProductIdentityScope?,
    private val withdraw: (LoginFailure) -> Unit,
) {
    fun refused(failure: LoginFailure) {
        if (failure.kind !in statedRefusals) return
        notifyCurrent(failure)
    }

    fun accessFailure(failure: LoginFailure) {
        if (signInNeeded(failure)) notifyCurrent(failure)
    }

    private fun notifyCurrent(failure: LoginFailure) {
        post {
            if (started.matches(current())) withdraw(failure)
        }
    }
}
