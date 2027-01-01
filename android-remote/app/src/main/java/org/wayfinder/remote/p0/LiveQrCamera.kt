package org.wayfinder.remote.p0

import android.content.Context
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.hardware.display.DisplayManager
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.view.Surface
import android.view.TextureView
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

// The scanner screen owns this instance, including the permission and
// foreground checks. Each SurfaceTexture gets its own short-lived capture.
internal class LiveQrCamera(
    private val preview: TextureView,
    private val onRead: (String) -> Unit,
    private val onFailure: () -> Unit
) : AutoCloseable {
    private val main = Handler(Looper.getMainLooper())
    private val displays = preview.context.getSystemService(Context.DISPLAY_SERVICE) as DisplayManager
    private val cameraThread = HandlerThread("WayfinderCamera")
    private val decoder = Executors.newSingleThreadExecutor { Thread(it, "WayfinderScan") }
    private val pendingRead = AtomicBoolean()
    private var worker: Handler? = null
    private var current: LiveQrCameraSession? = null
    private var previewStarted = false
    private var closed = false

    private val displayListener = object : DisplayManager.DisplayListener {
        override fun onDisplayAdded(displayId: Int) = Unit
        override fun onDisplayRemoved(displayId: Int) = Unit
        override fun onDisplayChanged(displayId: Int) {
            if (displayId == preview.display?.displayId) refresh()
        }
    }

    private val textureListener = object : TextureView.SurfaceTextureListener {
        override fun onSurfaceTextureAvailable(texture: SurfaceTexture, width: Int, height: Int) {
            attach(texture)
        }

        override fun onSurfaceTextureSizeChanged(texture: SurfaceTexture, width: Int, height: Int) {
            if (texture === current?.texture) refresh()
        }

        override fun onSurfaceTextureDestroyed(texture: SurfaceTexture): Boolean {
            if (texture === current?.texture) detach()
            return true
        }

        override fun onSurfaceTextureUpdated(texture: SurfaceTexture) {
            if (!previewStarted && texture === current?.texture) {
                previewStarted = true
                refresh()
            }
        }
    }

    fun start() {
        if (closed || worker != null) return
        try {
            cameraThread.start()
            worker = Handler(cameraThread.looper)
            displays.registerDisplayListener(displayListener, main)
            preview.surfaceTextureListener = textureListener
            if (preview.isAvailable) preview.surfaceTexture?.let { attach(it) }
        } catch (_: Exception) {
            fail()
        }
    }

    private fun attach(texture: SurfaceTexture) {
        if (closed || current?.texture === texture) return
        val background = worker ?: return
        detach()
        val capture = LiveQrCameraSession(
            preview.context, texture, background, decoder,
            onReady = { source -> main.post { if (current === source) refresh() } },
            onRead = { source, frame, text ->
                if (pendingRead.compareAndSet(false, true)) {
                    main.post {
                        pendingRead.set(false)
                        if (current === source && frame === source.crop) onRead(text)
                    }
                }
            },
            onFailure = { source -> main.post { if (current === source) fail() } }
        )
        current = capture
        background.post { capture.open() }
    }

    private fun refresh() {
        val source = current ?: return
        val image = source.imageSize ?: return
        val degrees = when (preview.display?.rotation) {
            Surface.ROTATION_90 -> 90
            Surface.ROTATION_180 -> 180
            Surface.ROTATION_270 -> 270
            else -> 0
        }
        val view = LiveQrSize(preview.width, preview.height)
        val transform = liveQrTransform(image, view, source.orientation, degrees, source.front)
        if (transform == null) {
            source.crop = null
            return
        }
        val x = view.width / 2f
        val y = view.height / 2f
        preview.setTransform(Matrix().apply {
            setScale(transform.scaleX, transform.scaleY, x, y)
            postRotate(-degrees.toFloat(), x, y)
        })
        if (previewStarted && source.crop != transform.crop) source.crop = transform.crop
    }

    private fun detach() {
        val old = current ?: return
        current = null
        previewStarted = false
        old.cancel()
    }

    private fun fail() {
        if (closed) return
        close()
        onFailure()
    }

    override fun close() {
        if (closed) return
        closed = true
        if (preview.surfaceTextureListener === textureListener) preview.surfaceTextureListener = null
        displays.unregisterDisplayListener(displayListener)
        detach()
        val background = worker
        if (background == null) {
            decoder.shutdown()
            cameraThread.quitSafely()
        } else {
            // Release capture resources before terminating either queue.
            background.post {
                decoder.shutdown()
                cameraThread.quitSafely()
            }
        }
    }
}
