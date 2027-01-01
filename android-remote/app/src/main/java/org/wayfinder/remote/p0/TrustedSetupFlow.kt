package org.wayfinder.remote.p0

import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.net.URI
import java.time.Instant
import kotlin.coroutines.EmptyCoroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal enum class SetupCapture { CAMERA, LIVE, PHOTO }

internal class TrustedSetupViewModel : ViewModel() {
    var presentation by mutableStateOf<SetupStep?>(null)
        private set
    val flow = TrustedSetupFlow(viewModelScope, present = { presentation = it })
    var capture: SetupCapture? = null
    override fun onCleared() { flow.exit() }
}

/**
 * A single foreground owner, retained across configuration changes only. Browser
 * approval and Access login are separate, explicit continuations. Leaving for
 * anything else closes the session. Only a password field lives in Compose.
 */
internal class TrustedSetupFlow(
    private val scope: CoroutineScope,
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val elapsed: () -> Long = SystemClock::elapsedRealtime,
    private val present: (SetupStep?) -> Unit = {},
    private val release: (() -> Unit) -> Unit = { task -> Dispatchers.IO.dispatch(EmptyCoroutineContext) { task() } },
) {
    var step: SetupStep? = null
        private set(value) {
            field = value
            present(value)
        }
    private val commands = MutableStateFlow<SetupEffect?>(null)
    val effects = commands.asStateFlow()
    var effect: SetupEffect?
        get() = commands.value
        private set(value) { commands.value = value }

    private var owner: SetupOwner? = null
    private var locator: SetupLocator? = null
    private var attempt: SetupAttempt? = null
    private var action: Job? = null
    private var poll: Job? = null
    private var lifetime: Job? = null
    private var profile: SetupProfile? = null
    private var alias = ""
    private var link: SetupLink? = null
    private var zone: String? = null
    private var login: SetupLogin? = null
    private var accepted: URI? = null
    private var external = false
    val awaitingBrowser: Boolean get() = attempt != null && (external || accepted != null)
    @Volatile private var active = false

    fun begin(address: SetupLocator, credentials: SetupOwner) {
        exit()
        owner = credentials
        locator = address
        step = SetupStep.Password()
    }

    fun resume() {
        active = true
        external = false
        if (step == null || !valid()) return
        val callback = accepted
        if (callback != null) {
            accepted = null
            finishLogin(callback)
        } else if (effect == null && (step is SetupStep.Authorize ||
                (step as? SetupStep.Waiting)?.work in setOf(SetupWork.PREPARE, SetupWork.APPLY))) {
            schedulePoll(immediate = true)
        }
    }

    fun pause() {
        active = false
        poll?.cancel()
        poll = null
    }

    fun stopped(changing: Boolean, locked: Boolean) {
        if (attempt == null) return
        if (!locked && (changing || external || accepted != null)) return
        fail(interruption())
    }

    fun changedNetwork() {
        if (attempt != null) fail(interruption())
    }

    private fun interruption(otherwise: SetupIssue = SetupIssue.INTERRUPTED): SetupIssue = when ((step as? SetupStep.Waiting)?.work) {
        SetupWork.REDEEM -> SetupIssue.LOGIN_INTERRUPTED
        SetupWork.RECHECK -> SetupIssue.LOCAL_INTERRUPTED
        SetupWork.BIND -> SetupIssue.INVITE_INTERRUPTED
        SetupWork.CLAIM -> SetupIssue.CLAIM_INTERRUPTED
        SetupWork.CONFIRM, SetupWork.THAW, SetupWork.APPLY -> SetupIssue.UNCERTAIN
        SetupWork.CHECK -> SetupIssue.AUTHORITY
        SetupWork.REVOKE -> SetupIssue.REVOKE_UNKNOWN
        else -> otherwise
    }

    fun exit() {
        clear(cancel = true)
        step = null
        owner = null
        locator = null
    }

    private fun clear(cancel: Boolean) {
        action?.cancel()
        action = null
        poll?.cancel()
        poll = null
        lifetime?.cancel()
        lifetime = null
        effect = null
        profile = null
        alias = ""
        login = null
        accepted = null
        link = null
        zone = null
        external = false
        attempt?.retire(cancel, release)
        attempt = null
    }

    private fun fail(reason: SetupIssue) {
        clear(cancel = true)
        step = if (reason == SetupIssue.DENIED) SetupStep.Password(reason) else SetupStep.Stopped(reason)
    }

    private fun valid(): Boolean {
        if (owner?.current?.invoke() != true) {
            exit()
            return false
        }
        if (attempt?.live() == false) {
            fail(interruption(SetupIssue.EXPIRED))
            return false
        }
        return true
    }

    fun send(shown: SetupStep, event: SetupAction) {
        if (!active || shown !== step || !valid()) {
            if (event is SetupAction.Verify) event.secret.fill(0)
            return
        }
        if (event is SetupAction.Verify) {
            if (shown is SetupStep.Password) verify(event.secret) else event.secret.fill(0)
            return
        }
        when (event) {
            SetupAction.Exit -> exit()
            SetupAction.Back -> when (shown) {
                is SetupStep.Remove -> step = shown.list
                is SetupStep.Phones -> review()
                else -> exit()
            }
            SetupAction.Again -> if (shown is SetupStep.Stopped) step = SetupStep.Password()
            SetupAction.Start -> if (shown is SetupStep.Available)
                work(SetupWork.PREPARE, { it.channel.start() }, ::advanceCloud)
            SetupAction.Browser -> reopen(shown)
            SetupAction.EnrollAuthenticator -> if (shown is SetupStep.Access ||
                shown is SetupStep.Review && shown.issue == SetupIssue.ACCESS) enrollAuthenticator()
            is SetupAction.Select -> if (shown is SetupStep.Choose && event.freeConfirmed && event.zone in shown.zones) {
                zone = event.zone
                work(SetupWork.APPLY, { it.channel.select(event.zone, event.freeConfirmed) }, ::advanceCloud)
            }
            SetupAction.Thaw -> if (shown is SetupStep.Review && shown.frozen) thaw()
            SetupAction.Phones -> if (shown is SetupStep.Review)
                work(SetupWork.PHONES, { it.channel.phones() }) { step = SetupStep.Phones(it) }
            is SetupAction.Remove -> if (shown is SetupStep.Phones && !event.phone.self && event.phone in shown.phones)
                step = SetupStep.Remove(shown, event.phone)
            SetupAction.Revoke -> if (shown is SetupStep.Remove && !shown.phone.self &&
                shown.phone in shown.list.phones) {
                work(SetupWork.REVOKE, { it.channel.revoke(shown.phone.id) }) {
                    step = SetupStep.Phones(it, revoked = true)
                }
            }
            is SetupAction.Bind -> if (shown is SetupStep.Review && !shown.frozen &&
                (!event.maintain || !shown.existing && shown.maintenance.isNotEmpty())) {
                beginLogin(SetupConsent(requireNotNull(profile), shown.alias, event.maintain, shown.existing))
            }
            is SetupAction.Verify -> Unit
        }
    }

    private fun verify(password: ByteArray) {
        val address = requireNotNull(locator)
        val pending = SetupAttempt(requireNotNull(owner), elapsed)
        attempt = pending
        lifetime = scope.launch {
            delay(30 * 60_000L)
            if (pending === attempt) fail(interruption(SetupIssue.EXPIRED))
        }
        work(SetupWork.VERIFY, { it.open(address, password) }) { reply ->
            when (reply) {
                SetupReply.Available -> step = SetupStep.Available()
                is SetupReply.Configured -> configured(reply.profile)
                else -> fail(SetupIssue.INVALID)
            }
        }.invokeOnCompletion { password.fill(0) }
    }

    /** The system browser is opened only from a deliberate grant or sign-in action. */
    private fun advanceCloud(reply: SetupReply) {
        when {
            reply == SetupReply.Working -> schedulePoll()
            reply is SetupReply.Authorize && zone == null -> {
                val previous = link
                if (previous != null && previous.uri != reply.link.uri) return fail(SetupIssue.INVALID)
                if (previous == null) {
                    link = reply.link
                    step = SetupStep.Authorize(reply.link.code)
                    effect = SetupEffect.Browse(reply.link.uri)
                } else schedulePoll()
            }
            reply is SetupReply.Choose && zone == null && link != null -> {
                link = null
                step = SetupStep.Choose(reply.zones, reply.email)
            }
            reply is SetupReply.Configured && zone != null && reply.profile.host == "wayfinder.$zone" ->
                configured(reply.profile)
            else -> fail(SetupIssue.INVALID)
        }
    }

    private fun schedulePoll(immediate: Boolean = false) {
        poll?.cancel()
        if (!active || effect != null || action?.isActive == true) return
        val forAttempt = attempt ?: return
        poll = scope.launch {
            if (!immediate) delay(2_500L)
            if (!active || external || effect != null || attempt !== forAttempt || !valid()) return@launch
            val next = if (zone == null) SetupWork.PREPARE else SetupWork.APPLY
            work(next, { it.channel.poll() }, ::advanceCloud)
        }
    }

    private fun configured(value: SetupProfile) {
        profile = value
        alias = requireNotNull(owner).phoneName + " · " + requireNotNull(attempt).id.take(6)
        review()
    }

    private fun review(issue: SetupIssue? = null) {
        val router = requireNotNull(profile)
        val current = requireNotNull(attempt)
        step = SetupStep.Review(router.host, current.id, alias, current.existing, router.frozen,
            router.scope, router.maintenance, issue)
    }

    private fun thaw() {
        val previous = requireNotNull(profile)
        work(SetupWork.THAW, { it.channel.thaw() }) { result ->
            if (result.binding != previous.binding) fail(SetupIssue.INVALID) else configured(result)
        }
    }

    private fun beginLogin(consent: SetupConsent) {
        work(SetupWork.SIGN_IN, { SetupLogin(it.access.begin(consent.profile), consent) }) { started ->
            login = started
            step = SetupStep.Access()
            effect = SetupEffect.Browse(started.request.browser)
        }
    }

    private fun reopen(shown: SetupStep) {
        if (external || effect != null || action != null) return
        when (shown) {
            is SetupStep.Authorize -> {
                poll?.cancel()
                effect = SetupEffect.Browse(requireNotNull(link).uri)
            }
            is SetupStep.Access -> {
                val request = requireNotNull(login)
                if (Instant.now().isBefore(request.request.expiresAt)) effect = SetupEffect.Browse(request.request.browser)
                else {
                    login = null
                    review(SetupIssue.ACCESS)
                }
            }
            else -> Unit
        }
    }

    /** Leaving a sign-in for MFA enrollment invalidates the old PKCE callback and consent. */
    private fun enrollAuthenticator() {
        if (external || effect != null || action != null) return
        val router = profile?.takeUnless { it.frozen } ?: return
        login = null
        accepted = null
        review()
        effect = SetupEffect.Browse(router.authenticatorEnrollment)
    }

    /** A malformed or unrelated external Intent never consumes an outstanding login. */
    fun callback(raw: String) {
        val pending = login ?: return
        if (step !is SetupStep.Access || accepted != null || effect != null || raw.length > 8448 || !valid()) return
        val uri = runCatching { URI(raw) }.getOrNull() ?: return
        val rejected = runCatching { callbackCode(pending.request, uri, Instant.now()) }.exceptionOrNull()
        if (rejected != null) {
            // Only a denial carrying this exact state can end the pending request.
            if (rejected is LoginFailure && rejected.label == FailureLabel.CALLBACK_DECLINED) {
                external = false
                login = null
                review(SetupIssue.ACCESS)
            }
            return
        }
        external = false
        if (active) finishLogin(uri) else accepted = uri
    }

    private fun finishLogin(uri: URI) {
        val issued = login ?: return
        login = null
        task(SetupWork.REDEEM, { current ->
            signSetupRequest(current, issued, uri, io, { active && current.live() }) { stage ->
                step = SetupStep.Waiting(stage)
            }
        }) { grant ->
            step = SetupStep.Waiting(SetupWork.CHECK)
            effect = SetupEffect.Check(issued.request, grant)
        }
    }

    fun take(command: SetupEffect): Boolean {
        if (effect !== command || !active || !valid()) return false
        effect = null
        when (command) {
            is SetupEffect.Browse -> external = true
            is SetupEffect.Check -> {
                clear(cancel = false)
                step = null
                owner = null
                locator = null
            }
        }
        return true
    }

    fun noBrowser() {
        if (external) fail(SetupIssue.BROWSER)
    }

    private fun <T> work(kind: SetupWork, call: (SetupAttempt) -> T, done: (T) -> Unit): Job =
        task(kind, { session -> withContext(io) {
            if (!session.live()) throw SetupFailure(SetupIssue.EXPIRED)
            call(session)
        } }, done)

    private fun <T> task(kind: SetupWork, call: suspend (SetupAttempt) -> T, done: (T) -> Unit): Job {
        val session = requireNotNull(attempt)
        check(action == null)
        if (step !is SetupStep.Authorize) step = SetupStep.Waiting(kind)
        val job = scope.launch(start = CoroutineStart.LAZY) {
            try {
                val reply = call(session)
                if (attempt !== session || !valid()) return@launch
                action = null
                done(reply)
            } catch (failure: CancellationException) {
                throw failure
            } catch (_: LinkageError) {
                if (attempt === session) fail(SetupIssue.UNSUPPORTED)
            } catch (failure: Exception) {
                if (attempt !== session) return@launch
                action = null
                when {
                    kind == SetupWork.REVOKE -> fail(SetupIssue.REVOKE_UNKNOWN)
                    kind == SetupWork.SIGN_IN && session.live() -> review(SetupIssue.ACCESS)
                    kind == SetupWork.REDEEM && failure is SetupFailure &&
                        failure.issue == SetupIssue.INTERRUPTED -> fail(interruption())
                    kind == SetupWork.REDEEM && (step as? SetupStep.Waiting)?.work == SetupWork.CLAIM &&
                        (failure is LoginFailure || failure is java.io.IOException) ->
                        fail(SetupIssue.CLAIM_INTERRUPTED)
                    failure is SetupFailure &&
                        (failure.issue == SetupIssue.NETWORK || failure.issue == SetupIssue.EXPIRED) ->
                        fail(interruption(failure.issue))
                    failure is SetupFailure -> fail(failure.issue)
                    failure is LoginFailure -> fail(SetupIssue.ACCESS)
                    else -> fail(SetupIssue.INVALID)
                }
            }
        }
        action = job
        job.start()
        return job
    }
}
