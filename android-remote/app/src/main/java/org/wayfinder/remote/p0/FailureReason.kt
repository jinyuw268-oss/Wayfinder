package org.wayfinder.remote.p0

import java.io.IOException
import java.time.Duration
import org.json.JSONObject

/** Why a management exchange did not complete. Drives the wording and what may be kept. */
internal enum class FailureKind {
    NETWORK,
    ACCESS_REJECTED,
    SERVICE_UNAVAILABLE,
    UNSUPPORTED,
    ROUTER_IDENTITY,
    CLOCK_SKEW,
    VERSION,
    REVOKED,
    FROZEN,
    APPROVAL_REQUIRED,
    REFUSED,
    DENIED,
    OTHER,
}

/** HTTP status of an upgrade that did not open the management channel; 0 when no response arrived. */
internal fun upgradeFailure(status: Int): LoginFailure = when (status) {
    0 -> LoginFailure(FailureLabel.NO_CONNECTION, FailureKind.NETWORK)
    401, 403 -> LoginFailure(FailureLabel.LOGIN_REJECTED, FailureKind.ACCESS_REJECTED)
    101, 404 -> LoginFailure(FailureLabel.SERVICE_MISMATCH,
        FailureKind.UNSUPPORTED)
    429 -> LoginFailure(FailureLabel.SERVICE_BUSY, FailureKind.SERVICE_UNAVAILABLE)
    in 500..599 -> LoginFailure(FailureLabel.SERVICE_HTTP, FailureKind.SERVICE_UNAVAILABLE, number = status.toLong())
    else -> LoginFailure(FailureLabel.HTTP, number = status.toLong())
}

/** [difference] is router time minus phone time, read from a time the router issued. */
internal fun clockFailure(difference: Duration) = LoginFailure(
    FailureLabel.CLOCK_SKEW, FailureKind.CLOCK_SKEW, number = difference.abs().seconds,
)

internal fun versionFailure(major: Int) = LoginFailure(
    FailureLabel.VERSION, FailureKind.VERSION, number = major.toLong(),
)

/** Reasons the router states for a phone it recognizes. Each has its own screen. */
internal val statedRefusals = setOf(FailureKind.REVOKED, FailureKind.FROZEN, FailureKind.APPROVAL_REQUIRED)

/** A refusal takes the place of the ready reply and carries a status field, which ready never does. */
internal fun refusalOf(reply: JSONObject): LoginFailure? {
    if (!reply.has("status")) return null
    val known = reply.keys().asSequence().toSet() == setOf("protocolMajor", "status", "error", "retryable") &&
        reply.opt("protocolMajor") == 1 && reply.opt("status") == "error" && reply.opt("retryable") is Boolean
    // A contradictory reply must never select a state that erases the local binding.
    val code = reply.opt("error")
    val retry = reply.opt("retryable")
    return when {
        known && code == "deviceRevoked" && retry == false -> LoginFailure(FailureLabel.REVOKED, FailureKind.REVOKED)
        known && code == "remoteFrozen" && retry == true -> LoginFailure(FailureLabel.FROZEN, FailureKind.FROZEN)
        known && code == "approvalRequired" && retry == true ->
            LoginFailure(FailureLabel.APPROVAL_REQUIRED, FailureKind.APPROVAL_REQUIRED)
        else -> LoginFailure(FailureLabel.SESSION_REFUSED, FailureKind.REFUSED)
    }
}

/** A failure after the channel was asked for. [identityRejected] comes from the pinned certificate check. */
internal fun channelFailure(stage: FailureLabel, cause: Exception, identityRejected: Boolean): LoginFailure = when {
    identityRejected -> LoginFailure(
        FailureLabel.IDENTITY,
        FailureKind.ROUTER_IDENTITY)
    cause is IOException -> LoginFailure(FailureLabel.CHANNEL_INTERRUPTED, FailureKind.NETWORK, detail = stage)
    else -> LoginFailure(FailureLabel.CHANNEL_INVALID, detail = stage)
}

/** Transport trouble says nothing about authority, so verified pages and saved connections stay. */
internal fun transientFailure(cause: Throwable?): Boolean =
    (cause as? LoginFailure)?.kind.let { it == FailureKind.NETWORK || it == FailureKind.SERVICE_UNAVAILABLE }

/** An explicit session refusal invalidates every page, even if it arrived during a catalog read. */
internal fun sessionRefused(cause: Throwable?): Boolean = when ((cause as? LoginFailure)?.kind) {
    FailureKind.ACCESS_REJECTED, FailureKind.ROUTER_IDENTITY, FailureKind.REFUSED -> true
    in statedRefusals -> true
    else -> false
}
