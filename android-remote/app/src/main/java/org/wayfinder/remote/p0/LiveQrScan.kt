package org.wayfinder.remote.p0

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import java.time.Instant

/** Both image sources use the same strict readers. A locator is never an invitation. */
internal sealed interface ScannedPairCode {
    class Address(val locator: SetupLocator) : ScannedPairCode
    class Invitation(val pairing: QrPairing) : ScannedPairCode
}

internal fun scannedPairCode(text: String, acceptLocator: Boolean, now: Instant): ScannedPairCode {
    if (acceptLocator) SetupLocator.parse(text)?.let { return ScannedPairCode.Address(it) }
    return ScannedPairCode.Invitation(parseQrPairing(text, now))
}

internal class LiveQrRequest(
    val read: (String) -> Unit, val fail: () -> Unit, val photo: () -> Unit, val close: () -> Unit,
) {
    var issue by mutableStateOf<ProductCaptureIssue?>(null)
}

/** The retained owner holds only the requested source. No camera, frame or QR text survives rotation. */
internal class LiveQrScan(
    private val activity: ComponentActivity,
    private val owner: () -> TrustedSetupViewModel,
    private val current: () -> Boolean,
    private val parse: (String) -> ScannedPairCode,
    private val accept: (ScannedPairCode) -> Unit,
    private val report: (ProductCaptureIssue) -> Unit,
    private val pickPhoto: () -> Unit,
    private val dismiss: () -> Unit,
) {
    var request by mutableStateOf<LiveQrRequest?>(null)
        private set

    // Keep the registration slot that preceded the photo picker in the previous version.
    private val permission = activity.registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (owner().capture == SetupCapture.CAMERA) {
            when {
                !current() -> cancel()
                !granted || !allowed() -> failed(ProductCaptureIssue.RESTRICTED)
                else -> preview()
            }
        }
    }

    private fun allowed() = activity.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED

    fun start() {
        if (!current() || owner().capture != null) return
        if (!activity.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            report(ProductCaptureIssue.NO_HANDLER)
            return
        }
        if (allowed()) return preview()
        owner().capture = SetupCapture.CAMERA
        try {
            permission.launch(Manifest.permission.CAMERA)
        } catch (e: Exception) {
            failed(productCaptureFailure(e))
        }
    }

    fun resume() {
        if (owner().capture != SetupCapture.LIVE) return
        when {
            !current() -> cancel()
            !allowed() -> failed(ProductCaptureIssue.RESTRICTED)
            request == null -> preview()
        }
    }

    fun cancel() {
        request = null
        if (owner().capture != SetupCapture.PHOTO) owner().capture = null
    }

    private fun failed(issue: ProductCaptureIssue) {
        cancel()
        report(issue)
    }

    private fun preview() {
        owner().capture = SetupCapture.LIVE
        lateinit var pending: LiveQrRequest
        fun owns() = request === pending && owner().capture == SetupCapture.LIVE
        fun visible() = owns() && current() && activity.hasWindowFocus() &&
            activity.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)
        fun leave(action: () -> Unit) {
            if (owns()) {
                cancel()
                action()
            }
        }
        pending = LiveQrRequest(
            read = read@{ value ->
                if (!visible()) return@read
                val code = try {
                    parse(value)
                } catch (e: Exception) {
                    // An unrelated QR may pass through the viewfinder. Keep looking for a valid one.
                    pending.issue = if (e is ExpiredPairQr) ProductCaptureIssue.EXPIRED else ProductCaptureIssue.OTHER_CODE
                    return@read
                }
                if (allowed()) leave { accept(code) } else failed(ProductCaptureIssue.RESTRICTED)
            },
            fail = {
                if (owns()) failed(if (allowed()) ProductCaptureIssue.UNAVAILABLE else ProductCaptureIssue.RESTRICTED)
            },
            photo = { if (visible()) leave(pickPhoto) },
            close = { leave(dismiss) },
        )
        request = pending
    }
}
