package org.wayfinder.remote.p0

import androidx.compose.runtime.mutableStateOf
import java.time.Instant
import org.wayfinder.remote.p0.ui.v1.WfV1Access
import org.wayfinder.remote.p0.ui.v1.flow.WfPairIntent
import org.wayfinder.remote.p0.ui.v1.flow.WfPairState

/** Per-foreground fields. A recreated host can reload a saved binding, never a draft invitation. */
internal class ConnectionFields {
    val domain = mutableStateOf("")
    val issuer = mutableStateOf("")
    val router = mutableStateOf("")
    val pin = mutableStateOf("")
    val client = mutableStateOf("")
    val phoneAlias = mutableStateOf("")
    val invitation = mutableStateOf("")
    val loggedIn = mutableStateOf(false)
    val refreshable = mutableStateOf(false)
}

internal enum class ConnectionField { DOMAIN, ISSUER, ROUTER, PIN, CLIENT, ALIAS, INVITATION }

internal enum class ConnectionBlock { PROFILE_CHANGED, SIGN_IN, EXPIRED, NO_RENEWAL, LOCK_SCREEN }

internal enum class ConnectionIntent {
    GUIDE, LOGIN, LOCK, VERIFY, RENEW, COPY_PUBLIC, SIGN_OUT, RESET, UNBIND,
    SAVE, RESTORE, SCAN, CAMERA, PHOTO, SETTINGS, MANUAL, CLOSE_SCAN, SUBMIT,
    PREVIEW_REPORT, SAVE_REPORT, CLOSE_REPORT,
}

/** The screen and the command sink ask for the same rules, at different times. */
internal class ConnectionRules(
    val signedIn: Boolean, val authorized: Boolean, val pending: Boolean,
    val busy: Boolean, val canLock: Boolean, val refreshable: Boolean, val persisted: Boolean,
    val protectedStorage: Boolean, val capture: Boolean,
    private val profileChanged: Boolean = false, private val sessionExpired: Boolean = false,
    val needsUnbind: Boolean = false,
) {
    val editable = !authorized || sessionExpired
    val canSave = signedIn && !persisted
    val canRestore = !signedIn && persisted && !needsUnbind
    val canUnbind = persisted || signedIn || needsUnbind
    val canCheck = signedIn && !authorized && !sessionExpired

    // A refusal for a different router leaves needsUnbind false. Conversely, a failed
    // local key deletion clears the transient refusal but leaves this flag set.
    fun showRevokedCleanup(access: WfV1Access, locked: Boolean) =
        needsUnbind && canUnbind && !locked && access != WfV1Access.LOCKED && access != WfV1Access.FROZEN

    fun reason(intent: ConnectionIntent): ConnectionBlock? {
        if (intent == ConnectionIntent.RESTORE)
            return ConnectionBlock.LOCK_SCREEN.takeUnless { protectedStorage }
        if (intent != ConnectionIntent.RENEW && intent != ConnectionIntent.SAVE) return null
        return when {
            profileChanged -> ConnectionBlock.PROFILE_CHANGED
            !signedIn -> ConnectionBlock.SIGN_IN
            sessionExpired -> ConnectionBlock.EXPIRED
            !refreshable -> ConnectionBlock.NO_RENEWAL
            intent == ConnectionIntent.SAVE && !protectedStorage -> ConnectionBlock.LOCK_SCREEN
            else -> null
        }
    }

    fun accepts(field: ConnectionField) = !busy && !pending && !needsUnbind && when (field) {
        ConnectionField.INVITATION, ConnectionField.ALIAS -> signedIn && !sessionExpired
        else -> editable
    }

    fun accepts(intent: ConnectionIntent): Boolean {
        if (intent == ConnectionIntent.CLOSE_SCAN) return capture
        if (intent == ConnectionIntent.CLOSE_REPORT) return true
        if (busy) return false
        if (needsUnbind) return intent == ConnectionIntent.UNBIND && canUnbind
        if (pending && !sessionExpired && intent !in setOf(ConnectionIntent.VERIFY, ConnectionIntent.SCAN)) return false
        return when (intent) {
            ConnectionIntent.GUIDE -> !signedIn
            ConnectionIntent.LOGIN -> editable
            ConnectionIntent.LOCK -> authorized && canLock && !sessionExpired
            ConnectionIntent.VERIFY -> canCheck
            ConnectionIntent.RENEW -> reason(intent) == null
            ConnectionIntent.COPY_PUBLIC, ConnectionIntent.PREVIEW_REPORT,
            ConnectionIntent.SAVE_REPORT -> true
            ConnectionIntent.SIGN_OUT -> signedIn
            ConnectionIntent.RESET -> !signedIn
            ConnectionIntent.UNBIND -> canUnbind
            ConnectionIntent.SAVE -> canSave && reason(intent) == null
            ConnectionIntent.RESTORE -> canRestore && reason(intent) == null
            ConnectionIntent.SCAN -> true
            ConnectionIntent.CAMERA, ConnectionIntent.PHOTO -> capture
            ConnectionIntent.SETTINGS, ConnectionIntent.MANUAL -> capture
            ConnectionIntent.SUBMIT -> signedIn && !sessionExpired
            ConnectionIntent.CLOSE_SCAN, ConnectionIntent.CLOSE_REPORT -> true
        }
    }
}

internal class ConnectionDisplay(
    val rules: ConnectionRules, val domain: String, val issuer: String, val router: String,
    val pin: String, val client: String, val phoneAlias: String,
    val recoverySetup: Boolean, val importedUntil: Instant?, val awaiting: Boolean,
    val sheet: WfPairState?, val issue: ProductCaptureIssue?, val report: DiagnosticExportDisplay,
    val canFocus: Boolean,
)

internal class ConnectionEvents(
    val send: (ConnectionIntent) -> Unit,
    val edit: (ConnectionField, String) -> Unit,
    val pair: (WfPairIntent) -> Unit,
)
