package org.wayfinder.remote.p0

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings

internal fun productCaptureFailure(error: Exception): ProductCaptureIssue = when (error) {
    is ActivityNotFoundException -> ProductCaptureIssue.NO_HANDLER
    is SecurityException -> ProductCaptureIssue.RESTRICTED
    else -> ProductCaptureIssue.UNAVAILABLE
}

/** Only an explicit action opens this app's permission settings. Never forward scan contents. */
internal fun openProductCameraSettings(context: Context): ProductCaptureIssue? =
    productCameraSettings { action ->
        try {
            val page = Intent(action)
            if (action == Settings.ACTION_APPLICATION_DETAILS_SETTINGS)
                page.data = Uri.fromParts("package", context.packageName, null)
            context.startActivity(page)
            true
        } catch (_: ActivityNotFoundException) {
            false
        }
    }

/** Only a missing screen may fall back to the settings root. A restriction stops here. */
internal fun productCameraSettings(launch: (String) -> Boolean): ProductCaptureIssue? {
    try {
        if (launch(Settings.ACTION_APPLICATION_DETAILS_SETTINGS) || launch(Settings.ACTION_SETTINGS)) return null
    } catch (_: Exception) {
        return ProductCaptureIssue.SETTINGS_UNAVAILABLE
    }
    return ProductCaptureIssue.SETTINGS_UNAVAILABLE
}
