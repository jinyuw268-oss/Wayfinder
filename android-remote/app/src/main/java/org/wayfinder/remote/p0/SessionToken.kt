package org.wayfinder.remote.p0

import java.time.Duration
import java.time.Instant

/** A minute of headroom for normal grants, half the lifetime for short grants. */
internal fun refreshAt(issued: Instant, expires: Instant): Instant =
    maxOf(expires.minusSeconds(60), issued.plus(Duration.between(issued, expires).dividedBy(2)))

/**
 * The timer and individual requests share the same retry limit. Changes happen under the
 * session lock. The UI can read the next wake time without waiting for a network call.
 */
internal class TokenRefreshSchedule(initial: Token, issued: Instant) {
    @Volatile private var next = refreshAt(issued, initial.exp)
    private var retrySeconds = 15L
    private var outage: LoginFailure? = null

    fun backgroundDelay(now: Instant): Long = Duration.between(now, next).toMillis().coerceAtLeast(15_000L)

    fun rotated(token: Token, issued: Instant) {
        next = refreshAt(issued, token.exp)
        retrySeconds = 15L
        outage = null
    }

    fun usable(current: Token, clock: () -> Instant, refresh: (Token) -> Token): Token {
        if (current.refresh == null) return current
        val now = clock()
        if (now.isBefore(next)) {
            if (now.isBefore(current.exp.minusSeconds(2))) return current
            // An actual request can refresh a very short grant before the timer, except during an outage.
            outage?.let { throw it }
        }
        return try {
            refresh(current).also { rotated(it, clock()) }
        } catch (failure: LoginFailure) {
            if (!transientFailure(failure)) throw failure
            val ended = clock()
            outage = failure
            next = ended.plusSeconds(retrySeconds)
            retrySeconds = minOf(retrySeconds * 2, 60L)
            if (ended.isBefore(current.exp.minusSeconds(2))) current else throw failure
        }
    }
}

/** A refusal by the login service or the access check, unlike an outage, needs a new sign-in. */
internal fun signInNeeded(failure: Throwable?): Boolean =
    (failure as? LoginFailure)?.kind == FailureKind.ACCESS_REJECTED
