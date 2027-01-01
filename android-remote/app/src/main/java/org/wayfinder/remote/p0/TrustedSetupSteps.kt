package org.wayfinder.remote.p0

import java.net.URI

internal enum class SetupWork {
    VERIFY, PREPARE, APPLY, THAW, PHONES, REVOKE, SIGN_IN, REDEEM, RECHECK, BIND, CLAIM, CONFIRM, CHECK,
}

/** Renderable information only. The connection handle, login request and credentials stay with the controller. */
internal sealed interface SetupStep {
    class Password(val issue: SetupIssue? = null) : SetupStep
    class Waiting(val work: SetupWork) : SetupStep
    class Available : SetupStep
    class Authorize(val code: String) : SetupStep {
        override fun toString() = "[Cloudflare browser confirmation]"
    }
    class Choose(val zones: List<String>, val email: String) : SetupStep
    class Review(
        val host: String, val deviceId: String, val alias: String, val existing: Boolean, val frozen: Boolean,
        val scope: List<String>, val maintenance: List<String>, val issue: SetupIssue? = null,
        val loginReady: Boolean = false,
    ) : SetupStep
    class Phones(val phones: List<SetupPhone>, val revoked: Boolean = false) : SetupStep
    class Remove(val list: Phones, val phone: SetupPhone) : SetupStep
    class Access : SetupStep
    class Stopped(val reason: SetupIssue) : SetupStep
}

internal sealed interface SetupAction {
    class Verify(val secret: ByteArray) : SetupAction {
        override fun toString() = "[private local password]"
    }
    data object Start : SetupAction
    data object Browser : SetupAction
    data object EnrollAuthenticator : SetupAction
    class Select(val zone: String, val freeConfirmed: Boolean) : SetupAction
    data object Thaw : SetupAction
    data object Phones : SetupAction
    class Remove(val phone: SetupPhone) : SetupAction
    data object Revoke : SetupAction
    class Bind(val maintain: Boolean) : SetupAction
    data object Again : SetupAction
    data object Back : SetupAction
    data object Exit : SetupAction
}

/** A one-shot command to the foreground Activity, never routed through saved state or an Intent extra. */
internal sealed interface SetupEffect {
    class Browse(val uri: URI) : SetupEffect
    class Check(val request: SetupGrant) : SetupEffect {
        val grant get() = request.token
    }
}

internal class SetupDisplay(
    val step: SetupStep, val protectedStorage: Boolean, val canConfirm: Boolean, val send: (SetupAction) -> Unit,
)
