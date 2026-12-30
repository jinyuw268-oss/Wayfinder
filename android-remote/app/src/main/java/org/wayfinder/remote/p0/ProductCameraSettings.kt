package org.wayfinder.remote.p0

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.provider.Settings

internal fun productCaptureFailure(error: Exception): ProductCaptureIssue = when (error) {
    is ActivityNotFoundException -> ProductCaptureIssue.NO_HANDLER
    is SecurityException -> ProductCaptureIssue.RESTRICTED
    else -> ProductCaptureIssue.UNAVAILABLE
}

/** This app has no CAMERA permission. Open system settings only on an explicit user action.
 * Do not send the photo URI, invitation, service or any other application data. */
internal fun openProductCameraSettings(context: Context): ProductCaptureIssue? =
    productCameraSettings { action ->
        try {
            context.startActivity(Intent(action))
            true
        } catch (_: ActivityNotFoundException) {
            false
        }
    }

/** Only a missing screen may fall back to the settings root. A restriction stops here. */
internal fun productCameraSettings(launch: (String) -> Boolean): ProductCaptureIssue? {
    try {
        if (launch(Settings.ACTION_PRIVACY_SETTINGS) || launch(Settings.ACTION_SETTINGS)) return null
    } catch (_: Exception) {
        return ProductCaptureIssue.SETTINGS_UNAVAILABLE
    }
    return ProductCaptureIssue.SETTINGS_UNAVAILABLE
}
