package org.wayfinder.remote.p0

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.ImageFormat
import android.graphics.SurfaceTexture
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CaptureRequest
import android.hardware.camera2.params.OutputConfiguration
import android.hardware.camera2.params.SessionConfiguration
import android.media.Image
import android.media.ImageReader
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.Surface
import java.util.concurrent.Executor
import java.util.concurrent.atomic.AtomicBoolean

// All device and stream operations run on the camera handler. The decoder owns
// at most one acquired Image and releases it before its reader can be closed.
internal class LiveQrCameraSession(
    private val context: Context,
    val texture: SurfaceTexture,
    private val worker: Handler,
    private val decoder: Executor,
    private val onReady: (LiveQrCameraSession) -> Unit,
    private val onRead: (LiveQrCameraSession, LiveQrCrop, String) -> Unit,
    private val onFailure: (LiveQrCameraSession) -> Unit
) {
    @Volatile var crop: LiveQrCrop? = null
    @Volatile var imageSize: LiveQrSize? = null
        private set
    var orientation = 0
        private set
    var front = false
        private set

    @Volatile private var stopped = false
    private val main = Handler(Looper.getMainLooper())
    private val callbacks = Executor { task ->
        // An in-flight open can finish after the screen has gone away.
        // Keep receiving the callback so its late device gets closed too.
        if (stopped || !worker.post(task)) main.post(task)
    }
    private lateinit var info: CameraCharacteristics
    private lateinit var streams: List<LiveQrStreams>
    private var device: CameraDevice? = null
    private var session: CameraCaptureSession? = null
    private var surface: Surface? = null
    private var reader: ImageReader? = null
    private val decoding = AtomicBoolean()
    private val cadence = LiveQrCadence()
    private var firstFrame = true
    private val timeout = Runnable { fail() }

    fun open() {
        if (stopped) return
        try {
            val manager = context.getSystemService(CameraManager::class.java) ?: return fail()
            val candidates = manager.cameraIdList.mapNotNull { id ->
                runCatching { id to manager.getCameraCharacteristics(id) }.getOrNull()
            }.sortedBy { (_, data) ->
                when (data[CameraCharacteristics.LENS_FACING]) {
                    CameraCharacteristics.LENS_FACING_BACK -> 0
                    CameraCharacteristics.LENS_FACING_FRONT -> 1
                    else -> 2
                }
            }
            for ((id, data) in candidates) {
                val map = data[CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP] ?: continue
                val previews = map.getOutputSizes(SurfaceTexture::class.java) ?: continue
                val images = map.getOutputSizes(ImageFormat.YUV_420_888) ?: continue
                streams = liveQrStreams(
                    previews.map { LiveQrSize(it.width, it.height) },
                    images.map { LiveQrSize(it.width, it.height) }
                )
                if (streams.isEmpty()) continue
                info = data
                orientation = data[CameraCharacteristics.SENSOR_ORIENTATION] ?: continue
                front = data[CameraCharacteristics.LENS_FACING] == CameraCharacteristics.LENS_FACING_FRONT
                if (stopped || context.checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
                    return fail()
                }
                worker.postDelayed(timeout, 10_000)
                manager.openCamera(id, callbacks, deviceCallback)
                return
            }
            fail()
        } catch (_: Exception) {
            fail()
        }
    }

    private val deviceCallback = object : CameraDevice.StateCallback() {
        override fun onOpened(camera: CameraDevice) {
            if (stopped) return camera.close()
            device = camera
            configure(camera, 0)
        }

        override fun onDisconnected(camera: CameraDevice) {
            camera.close()
            fail()
        }

        override fun onError(camera: CameraDevice, error: Int) {
            camera.close()
            fail()
        }
    }

    private fun configure(camera: CameraDevice, index: Int) {
        if (stopped) return
        val pair = streams.getOrNull(index) ?: return fail()
        try {
            texture.setDefaultBufferSize(pair.preview.width, pair.preview.height)
            val display = Surface(texture).also { surface = it }
            val size = pair.analysis
            val input = ImageReader.newInstance(size.width, size.height, ImageFormat.YUV_420_888, 3)
            reader = input
            input.setOnImageAvailableListener({ frame -> acquire(frame) }, worker)
            val outputs = listOf(OutputConfiguration(display), OutputConfiguration(input.surface))
            val listener = object : CameraCaptureSession.StateCallback() {
                override fun onConfigured(active: CameraCaptureSession) {
                    if (stopped || input !== reader) return active.close()
                    session = active
                    try {
                        imageSize = size
                        onReady(this@LiveQrCameraSession)
                        repeatPreview(camera, active, display, input.surface)
                    } catch (_: Exception) {
                        fail()
                    }
                }

                override fun onConfigureFailed(active: CameraCaptureSession) {
                    active.close()
                    if (!stopped && input === reader) retry(camera, index)
                }
            }
            camera.createCaptureSession(
                SessionConfiguration(SessionConfiguration.SESSION_REGULAR, outputs, callbacks, listener)
            )
        } catch (_: Exception) {
            retry(camera, index)
        }
    }

    private fun retry(camera: CameraDevice, index: Int) {
        releaseStreams()
        configure(camera, index + 1)
    }

    private fun repeatPreview(
        camera: CameraDevice,
        active: CameraCaptureSession,
        display: Surface,
        analysis: Surface
    ) {
        val modes = info[CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES] ?: intArrayOf()
        val focus = listOf(
            CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE,
            CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_VIDEO,
            CaptureRequest.CONTROL_AF_MODE_AUTO,
            CaptureRequest.CONTROL_AF_MODE_MACRO
        ).firstOrNull { it in modes }
        val request = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
            addTarget(display)
            addTarget(analysis)
            if (focus != null) set(CaptureRequest.CONTROL_AF_MODE, focus)
            if (Build.VERSION.SDK_INT >= 31 &&
                info[CameraCharacteristics.SCALER_AVAILABLE_ROTATE_AND_CROP_MODES]
                    ?.contains(CaptureRequest.SCALER_ROTATE_AND_CROP_NONE) == true
            ) {
                set(CaptureRequest.SCALER_ROTATE_AND_CROP, CaptureRequest.SCALER_ROTATE_AND_CROP_NONE)
            }
        }
        active.setRepeatingRequest(request.build(), null, worker)
        if (focus == CaptureRequest.CONTROL_AF_MODE_AUTO || focus == CaptureRequest.CONTROL_AF_MODE_MACRO) {
            // Older cameras lock after a single AF trigger. Refocus periodically
            // so moving the phone closer to the screen doesn't require a tap.
            worker.post(object : Runnable {
                override fun run() {
                    if (stopped || active !== session) return
                    try {
                        request.set(CaptureRequest.CONTROL_AF_TRIGGER, CaptureRequest.CONTROL_AF_TRIGGER_CANCEL)
                        active.capture(request.build(), null, worker)
                        request.set(CaptureRequest.CONTROL_AF_TRIGGER, CaptureRequest.CONTROL_AF_TRIGGER_START)
                        active.capture(request.build(), null, worker)
                        worker.postDelayed(this, 2_000)
                    } catch (_: Exception) {
                        // Some fixed-focus drivers advertise optional AF but reject triggers.
                    }
                }
            })
        }
    }

    private fun acquire(input: ImageReader) {
        if (stopped || input !== reader) return
        try {
            val image = input.acquireLatestImage() ?: return
            val frame = crop
            if (frame == null || decoding.get() || !cadence.take(SystemClock.elapsedRealtime())) {
                image.close()
                return
            }
            decoding.set(true)
            try {
                decoder.execute {
                    try {
                        image.use {
                            if (!stopped && crop === frame) decode(it, frame)
                        }
                    } catch (_: Exception) {
                        fail()
                    } finally {
                        decoding.set(false)
                    }
                }
            } catch (error: Exception) {
                image.close()
                throw error
            }
        } catch (_: Exception) {
            fail()
        }
    }

    private fun decode(image: Image, frame: LiveQrCrop) {
        val size = imageSize ?: return
        if (image.width != size.width || image.height != size.height) return
        if (!image.cropRect.contains(frame.left, frame.top, frame.left + frame.width, frame.top + frame.height)) return
        val y = image.planes.firstOrNull() ?: return
        val bytes = frame.window(y.buffer, y.rowStride, y.pixelStride) ?: return
        if (firstFrame) {
            worker.removeCallbacks(timeout)
            firstFrame = false
        }
        val result = decodeLiveQr(bytes, frame.width, frame.height, y.rowStride, y.pixelStride) ?: return
        if (!stopped && crop === frame) onRead(this, frame, result)
    }

    private fun fail() {
        if (!stopped) onFailure(this)
    }

    fun cancel() {
        stopped = true
        crop = null
        worker.post {
            worker.removeCallbacks(timeout)
            runCatching { session?.close() }
            session = null
            runCatching { device?.close() }
            device = null
            releaseStreams()
        }
    }

    private fun releaseStreams() {
        reader?.let { input ->
            runCatching { input.setOnImageAvailableListener(null, null) }
            decoder.execute { input.close() }
        }
        reader = null
        runCatching { surface?.release() }
        surface = null
    }
}
