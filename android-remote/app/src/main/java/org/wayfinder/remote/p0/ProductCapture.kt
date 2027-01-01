package org.wayfinder.remote.p0

import androidx.annotation.StringRes

/** Keep permission, image loading, decoding and validation failures distinct. */
internal enum class ProductCaptureIssue(@get:StringRes val explanation: Int) {
    CANCELED(R.string.wf_access_capture_canceled),
    NO_HANDLER(R.string.wf_access_no_handler),
    RESTRICTED(R.string.wf_access_restricted),
    UNAVAILABLE(R.string.wf_access_unavailable),
    PHOTO_CANCELED(R.string.wf_access_photo_canceled),
    PHOTO_UNAVAILABLE(R.string.wf_access_photo_unavailable),
    INVALID(R.string.wf_access_invalid),
    OTHER_CODE(R.string.wf_scan_wrong_code),
    PENDING(R.string.wf_setup_in_progress),
    EXPIRED(R.string.wf_access_expired),
    SETTINGS_UNAVAILABLE(R.string.wf_access_settings_unavailable),
}

internal fun productCaptureReadFailure(
    error: Exception, fallback: ProductCaptureIssue = ProductCaptureIssue.INVALID,
): ProductCaptureIssue = if (error is ExpiredPairQr) ProductCaptureIssue.EXPIRED else fallback
