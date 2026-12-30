package org.wayfinder.remote.p0

import androidx.annotation.StringRes
import org.wayfinder.remote.p0.ui.v1.messageId

@get:StringRes
internal val FailureLabel.resource: Int
    get() = when (this) {
        FailureLabel.TOKEN_EXPIRED -> R.string.wf_failure_token_expired
        FailureLabel.TOKEN_RESPONSE -> R.string.wf_failure_token_response
        FailureLabel.DISCOVERY -> R.string.wf_failure_discovery
        FailureLabel.ISSUER_CHECK -> R.string.wf_failure_issuer_check
        FailureLabel.ENDPOINT -> R.string.wf_failure_endpoint
        FailureLabel.CLIENT_ID -> R.string.wf_failure_client_id
        FailureLabel.PKCE -> R.string.wf_failure_pkce
        FailureLabel.AUTH_QUERY -> R.string.wf_failure_auth_query
        FailureLabel.PROTECTED_READ -> R.string.wf_failure_protected_read
        FailureLabel.RESOURCE_ISSUER -> R.string.wf_failure_resource_issuer
        FailureLabel.RESOURCE_ORIGIN -> R.string.wf_failure_resource_origin
        FailureLabel.CLIENT_MISSING -> R.string.wf_failure_client_missing
        FailureLabel.CLIENT_REGISTRATION -> R.string.wf_failure_client_registration
        FailureLabel.REGISTERED_CLIENT -> R.string.wf_failure_registered_client
        FailureLabel.CODE_EXCHANGE -> R.string.wf_failure_code_exchange
        FailureLabel.NO_REFRESH -> R.string.wf_failure_no_refresh
        FailureLabel.REFRESH_INVALID -> R.string.wf_failure_refresh_invalid
        FailureLabel.REFRESH_DENIED -> R.string.wf_failure_refresh_denied
        FailureLabel.CALLBACK_EXPIRED -> R.string.wf_failure_callback_expired
        FailureLabel.CALLBACK_MISSING -> R.string.wf_failure_callback_missing
        FailureLabel.CALLBACK_TOO_LARGE -> R.string.wf_failure_callback_too_large
        FailureLabel.CALLBACK_FORMAT -> R.string.wf_failure_callback_format
        FailureLabel.CALLBACK_STATE -> R.string.wf_failure_callback_state
        FailureLabel.CALLBACK_MISMATCH -> R.string.wf_failure_callback_mismatch
        FailureLabel.CALLBACK_DECLINED -> R.string.wf_failure_callback_declined
        FailureLabel.CALLBACK_ISSUER -> R.string.wf_failure_callback_issuer
        FailureLabel.CALLBACK_CODE -> R.string.wf_failure_callback_code
        FailureLabel.OAUTH_NETWORK -> R.string.wf_failure_oauth_network
        FailureLabel.NO_CONNECTION -> R.string.wf_failure_no_connection
        FailureLabel.LOGIN_REJECTED -> R.string.wf_failure_login_rejected
        FailureLabel.SERVICE_MISMATCH -> R.string.wf_failure_service_mismatch
        FailureLabel.SERVICE_BUSY -> R.string.wf_failure_service_busy
        FailureLabel.REVOKED -> R.string.wf_failure_revoked
        FailureLabel.FROZEN -> R.string.wf_failure_frozen
        FailureLabel.APPROVAL_REQUIRED -> R.string.wf_failure_approval_required
        FailureLabel.SESSION_REFUSED -> R.string.wf_failure_session_refused
        FailureLabel.IDENTITY -> R.string.wf_failure_identity
        FailureLabel.CHANNEL_INTERRUPTED -> R.string.wf_failure_channel_interrupted
        FailureLabel.CHANNEL_INVALID -> R.string.wf_failure_channel_invalid
        FailureLabel.SERVICE_HTTP -> R.string.wf_failure_service_http
        FailureLabel.HTTP -> R.string.wf_failure_http
        FailureLabel.CLOCK_SKEW -> R.string.wf_failure_clock_skew
        FailureLabel.VERSION -> R.string.wf_failure_version
        FailureLabel.UNVERIFIED -> R.string.wf_failure_unverified
        FailureLabel.SAVED_CONNECTION -> R.string.wf_failure_saved_connection
        FailureLabel.PREVIEW_DENIED -> R.string.wf_failure_preview_denied
        FailureLabel.CATALOG_DENIED -> R.string.wf_failure_catalog_denied
        FailureLabel.MAINTENANCE_DENIED -> R.string.wf_failure_maintenance_denied
        FailureLabel.CONFIRMATION_REFUSED -> R.string.wf_failure_confirmation_refused
        FailureLabel.CONFIRMATION_EXPIRED -> R.string.wf_failure_confirmation_expired
        FailureLabel.READ_UNAVAILABLE -> R.string.wf_failure_read_unavailable
        FailureLabel.READ_CANCELED -> R.string.wf_failure_read_canceled
        FailureLabel.STAGE_UNAVAILABLE -> R.string.wf_failure_stage_unavailable
        FailureLabel.REFRESH_UNAVAILABLE -> R.string.wf_failure_refresh_unavailable
        FailureLabel.MAINTENANCE_UNAVAILABLE -> R.string.wf_failure_maintenance_unavailable
        FailureLabel.MAINTENANCE_CANCELED -> R.string.wf_failure_maintenance_canceled
        FailureLabel.INVITE_INVALID -> R.string.wf_failure_invite_invalid
        FailureLabel.PAIR_CANCELED -> R.string.wf_failure_pair_canceled
        FailureLabel.SESSION_CANCELED -> R.string.wf_failure_session_canceled
        FailureLabel.SECURE_CHANNEL -> R.string.wf_failure_secure_channel
        FailureLabel.PAIRING -> R.string.wf_failure_pairing
        FailureLabel.EVENTS -> R.string.wf_failure_events
        FailureLabel.FEED_CANDIDATE -> R.string.wf_failure_feed_candidate
        FailureLabel.CREDENTIAL_STAGE -> R.string.wf_failure_credential_stage
        FailureLabel.STRICT_PREVIEW -> R.string.wf_failure_strict_preview
        FailureLabel.STRICT_WRITE -> R.string.wf_failure_strict_write
        FailureLabel.DIAGNOSTICS -> R.string.wf_failure_diagnostics
        FailureLabel.REPLACEMENT -> R.string.wf_failure_replacement
        FailureLabel.RECOVERY -> R.string.wf_failure_recovery
        FailureLabel.DEVICE_MANAGEMENT -> R.string.wf_failure_device_management
        FailureLabel.READ -> R.string.wf_failure_read
        FailureLabel.MAINTENANCE -> R.string.wf_edition_maintenance_channel
        FailureLabel.PROTOCOL_UNSUPPORTED -> R.string.wf_failure_protocol_unsupported
        FailureLabel.CREDENTIAL_REPLY -> R.string.wf_failure_credential_reply
        FailureLabel.MAINTENANCE_REPLY -> R.string.wf_failure_maintenance_reply
        FailureLabel.FEED_REPLY -> R.string.wf_failure_feed_reply
        FailureLabel.INVITE_REPLY -> R.string.wf_failure_invite_reply
        FailureLabel.RECOVERY_CANCELED -> R.string.wf_failure_recovery_canceled
        FailureLabel.RECOVERY_EXPIRED -> R.string.wf_failure_recovery_expired
        FailureLabel.PLAN_INVALID -> R.string.wf_failure_plan_invalid
        FailureLabel.CAPABILITY_CHANGED -> R.string.wf_failure_capability_changed
        FailureLabel.OBJECT_DENIED -> R.string.wf_failure_object_denied
        FailureLabel.READ_UNVERIFIED -> R.string.wf_failure_read_unverified
        FailureLabel.REPLACE_INVALID -> R.string.wf_failure_replace_invalid
        FailureLabel.REPLACE_MATERIAL -> R.string.wf_failure_replace_material
        FailureLabel.RECOVERY_INVALID -> R.string.wf_failure_recovery_invalid
        FailureLabel.REPLACE_CANCELED -> R.string.wf_failure_replace_canceled
        FailureLabel.DEVICE_CHECK -> R.string.wf_failure_device_check
        FailureLabel.DEVICE_DENIED -> R.string.wf_failure_device_denied
        FailureLabel.RECOVERY_ABORTED -> R.string.wf_failure_recovery_aborted
        FailureLabel.REPLACE_NO_CHALLENGE -> R.string.wf_failure_replace_no_challenge
        FailureLabel.REPLACE_PROOF -> R.string.wf_failure_replace_proof
        FailureLabel.REPLACE_RECEIPT -> R.string.wf_failure_replace_receipt
        FailureLabel.REPLACE_CHALLENGE -> R.string.wf_failure_replace_challenge
        FailureLabel.REPLACE_ROUTER -> R.string.wf_failure_replace_router
        FailureLabel.REPLACE_BINDING -> R.string.wf_failure_replace_binding
        FailureLabel.REPLACE_AUTHORITY -> R.string.wf_failure_replace_authority
        FailureLabel.REPLACE_SCOPE -> R.string.wf_failure_replace_scope
        FailureLabel.REPLACE_DEVICE -> R.string.wf_failure_replace_device
        FailureLabel.REPLACE_ALIAS -> R.string.wf_failure_replace_alias
        FailureLabel.REPLACE_EXPIRY -> R.string.wf_failure_replace_expiry
        FailureLabel.REPLACE_TIME -> R.string.wf_failure_replace_time
        FailureLabel.FEED_DENIED -> R.string.wf_failure_feed_denied
        FailureLabel.FEED_UNKNOWN -> R.string.wf_feed_unknown_failure
        FailureLabel.FEED_UNCHANGED -> R.string.wf_failure_feed_unchanged
        FailureLabel.FEED_UNAVAILABLE -> R.string.wf_feed_retry_later
        FailureLabel.FEED_INVALID -> R.string.wf_feed_review_source
        FailureLabel.FEED_CONFLICT -> R.string.wf_feed_recheck_version
        FailureLabel.FEED_STORAGE -> R.string.wf_feed_local_storage
        FailureLabel.SCOPE_CHANGED -> R.string.wf_health_scope_changed
    }

/** Only typed numbers, the app version and fixed local labels may be substituted. */
internal fun Throwable?.renderFailure(text: (Int, Array<out Any>) -> String): String {
    fun plain(@StringRes id: Int) = text(id, emptyArray())
    fun unknown() = plain(FailureLabel.UNVERIFIED.resource)
    val failure = this as? LoginFailure ?: return unknown()
    failure.credentialIssue?.let { return plain(it.messageId) }
    val label = failure.label
    val args: Array<out Any> = when (label) {
        FailureLabel.SERVICE_HTTP, FailureLabel.HTTP, FailureLabel.CLOCK_SKEW ->
            arrayOf(failure.number ?: return unknown())
        FailureLabel.VERSION -> arrayOf<Any>(failure.number ?: return unknown(), BuildConfig.VERSION_NAME)
        FailureLabel.CHANNEL_INTERRUPTED, FailureLabel.CHANNEL_INVALID, FailureLabel.OAUTH_NETWORK,
        FailureLabel.FEED_UNCHANGED -> arrayOf(plain(failure.detail?.resource ?: return unknown()))
        else -> emptyArray()
    }
    return text(label.resource, args)
}
