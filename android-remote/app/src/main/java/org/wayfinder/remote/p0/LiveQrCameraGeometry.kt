package org.wayfinder.remote.p0

import java.nio.ByteBuffer
import kotlin.math.abs

internal data class LiveQrSize(val width: Int, val height: Int) {
    val shortSide get() = minOf(width, height)
    val longSide get() = maxOf(width, height)

    fun fitsPreview() = shortSide in 1..1080 && longSide <= 1920
}

internal data class LiveQrStreams(val preview: LiveQrSize, val analysis: LiveQrSize)

// PRIV + YUV at PREVIEW size is supported even at the LEGACY hardware level.
// Match aspect ratios so both streams have the same field of view. Prefer a
// detailed square crop, with a separate VGA-sized fallback for small displays.
internal fun liveQrStreams(previews: List<LiveQrSize>, images: List<LiveQrSize>): List<LiveQrStreams> {
    val pairs = images.filter { it.fitsPreview() }.mapNotNull { image ->
        val preview = previews.filter { it.fitsPreview() && it.width * image.height == image.width * it.height }
            .minByOrNull { abs(it.width - image.width) } ?: return@mapNotNull null
        LiveQrStreams(preview, image)
    }
    val best = pairs.minByOrNull {
        abs(it.analysis.shortSide - 960) + (it.analysis.longSide - 1280).coerceAtLeast(0) / 2
    }
    val fallback = pairs.filter { it.analysis.longSide <= 640 && it.preview.longSide <= 640 }
        .maxByOrNull { it.analysis.shortSide }
    return listOfNotNull(best, fallback).distinct()
}

internal data class LiveQrCrop(val left: Int, val top: Int, val width: Int, val height: Int) {
    // Y planes may be direct, strided and lack padding on the last row.
    fun window(plane: ByteBuffer, row: Int, pixel: Int): ByteBuffer? {
        if (width <= 0 || height <= 0 || left < 0 || top < 0 || pixel <= 0 || row <= 0) return null
        if ((left.toLong() + width - 1) * pixel >= row) return null
        val start = plane.position() + top.toLong() * row + left.toLong() * pixel
        val end = start + (height - 1L) * row + (width - 1L) * pixel + 1
        if (end > plane.limit()) return null
        return plane.asReadOnlyBuffer().apply {
            position(start.toInt())
            limit(end.toInt())
        }.slice()
    }
}

internal data class LiveQrTransform(val scaleX: Float, val scaleY: Float, val crop: LiveQrCrop)

internal fun liveQrTransform(
    image: LiveQrSize,
    view: LiveQrSize,
    sensorDegrees: Int,
    displayDegrees: Int,
    front: Boolean
): LiveQrTransform? {
    if (view.shortSide <= 0 || !image.fitsPreview()) return null
    val relative = sensorDegrees - (if (front) -displayDegrees else displayDegrees)
    val swapped = relative % 180 != 0
    val rawWidth = if (swapped) view.height else view.width
    val rawHeight = if (swapped) view.width else view.height
    val fill = maxOf(rawWidth.toFloat() / image.width, rawHeight.toFloat() / image.height)
    // TextureView already applies sensor orientation and the front-facing
    // mirror. Undo its stretch, then the caller compensates display rotation.
    val physicalWidth = if (sensorDegrees % 180 == 0) image.width else image.height
    val physicalHeight = if (sensorDegrees % 180 == 0) image.height else image.width
    val visibleWidth = minOf(image.width.toLong(), image.height.toLong() * rawWidth / rawHeight).toInt()
    val visibleHeight = minOf(image.height.toLong(), image.width.toLong() * rawHeight / rawWidth).toInt()
    // Round inwards; no samples beyond either edge of the visible area.
    val x = (image.width - visibleWidth + 1) / 2
    val y = (image.height - visibleHeight + 1) / 2
    val crop = LiveQrCrop(x, y, image.width - 2 * x, image.height - 2 * y)
    if (crop.width <= 0 || crop.height <= 0) return null
    return LiveQrTransform(physicalWidth * fill / view.width, physicalHeight * fill / view.height, crop)
}

internal class LiveQrCadence {
    private var nextFrame = 0L

    fun take(nowMillis: Long): Boolean {
        if (nowMillis < nextFrame) return false
        nextFrame = nowMillis + 150
        return true
    }
}
