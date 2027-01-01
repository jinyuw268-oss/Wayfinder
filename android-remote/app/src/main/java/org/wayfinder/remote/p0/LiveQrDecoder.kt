package org.wayfinder.remote.p0

import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.NotFoundException
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import java.nio.ByteBuffer

private val hints = mapOf(DecodeHintType.TRY_HARDER to true, DecodeHintType.CHARACTER_SET to "UTF-8")
private val pure = hints + (DecodeHintType.PURE_BARCODE to true)

// The camera worker can reuse two cleared Y buffers. Never keep the camera's buffer,
// decoded text or larger photo buffers on the worker thread.
private const val PREVIEW_EDGE = 1080
private val packed = ThreadLocal<ByteArray>()
private val filtered = ThreadLocal<ByteArray>()
private fun ThreadLocal<ByteArray>.acquire(size: Int): ByteArray =
    get()?.takeIf { it.size == size } ?: ByteArray(size).also { if (size <= PREVIEW_EDGE * PREVIEW_EDGE) set(it) }

/** Read only the visible Y samples, from position to limit. The last row may have no trailing padding. */
internal fun decodeLiveQr(
    plane: ByteBuffer, width: Int, height: Int, rowStride: Int, pixelStride: Int,
): String? {
    if (width !in 21..QR_IMAGE_LIMIT || height !in 21..QR_IMAGE_LIMIT || pixelStride < 1) return null
    val rowBytes = (width - 1L) * pixelStride + 1
    if (rowStride < rowBytes || (height - 1L) * rowStride + rowBytes > plane.remaining()) return null
    val bytes = packed.acquire(width * height)
    return try {
        val view = plane.duplicate()
        val base = view.position()
        for (y in 0 until height) {
            val start = base + y * rowStride
            if (pixelStride == 1) {
                view.position(start)
                view.get(bytes, y * width, width)
            } else {
                for (x in 0 until width) bytes[y * width + x] = view.get(start + x * pixelStride)
            }
        }
        decodeQrLuma(bytes, width, height)
    } catch (_: RuntimeException) {
        // A closed image or unusable frame must not terminate the preview loop.
        null
    } finally {
        bytes.fill(0)
    }
}

private fun binary(data: ByteArray, width: Int, height: Int) = BinaryBitmap(HybridBinarizer(
    PlanarYUVLuminanceSource(data, width, height, 0, 0, width, height, false)
))

private fun candidate(image: BinaryBitmap): String? {
    val reader = QRCodeReader()
    return try {
        reader.decode(image, hints).text
    } catch (_: ReaderException) {
        // A clean, unrotated invitation can be sampled directly even if the finder missed it.
        try { reader.decode(image, pure).text } catch (_: ReaderException) { null }
    }
}

/** Retain the binary source entry point, including its ReaderException on an unreadable image. */
internal fun readPairQrImage(image: BinaryBitmap): String {
    candidate(image)?.let { return it }
    val side = minOf(image.width, image.height) / 2
    if (side >= 64 && image.isCropSupported) {
        candidate(image.crop((image.width - side) / 2, (image.height - side) / 2, side, side))?.let { return it }
    }
    throw NotFoundException.getNotFoundInstance()
}

/** Consumes a private scratch plane. Format checks remain with the setup locator and invitation parsers. */
internal fun decodeQrLuma(bytes: ByteArray, width: Int, height: Int): String? {
    if (width !in 21..QR_IMAGE_LIMIT || height !in 21..QR_IMAGE_LIMIT || bytes.size != width * height) return null
    if (bytes.all { it == bytes[0] }) return null
    try {
        return readPairQrImage(binary(bytes, width, height))
    } catch (_: ReaderException) {
        // A photographed screen can need a different sampling scale before binarization.
    }
    // Preserve the full preview resolution for dim codes. Bound work on larger photos.
    val step = if (maxOf(width, height) > PREVIEW_EDGE && minOf(width, height) >= 128) 2 else 1
    val w = width / step
    val h = height / step
    val side = minOf(320, minOf(width, height) / 3)
    val work = filtered.acquire(maxOf(w * h, 4 * side * side))
    try {
        if (side >= 64) {
            enlargeCenter(bytes, width, height, side, work)
            candidate(binary(work, 2 * side, 2 * side))?.let { return it }
        }
        // The same local threshold at two scales covers both distant and near displays.
        smooth(bytes, width, w, h, step, work)
        stretch(work, w, h, bytes)
        candidate(binary(bytes, w, h))?.let { return it }
        if (w < 84 || h < 84) return null
        shrink(work, w, h)
        stretch(work, w / 2, h / 2, bytes)
        return candidate(binary(bytes, w / 2, h / 2))
    } finally {
        work.fill(0)
    }
}

private fun ByteArray.gray(index: Int) = this[index].toInt() and 255

// Two output samples per axis at quarter-pixel offsets restore the finder's
// scan-line spacing when a distant screen gives only a few pixels per module.
private fun enlargeCenter(src: ByteArray, w: Int, h: Int, side: Int, dst: ByteArray) {
    val start = (h - side) / 2 * w + (w - side) / 2
    for (y in 0 until 2 * side) {
        val nextRow = if (y % 2 == 0) -w else w
        for (x in 0 until 2 * side) {
            val i = start + (y / 2) * w + x / 2
            val j = if (x % 2 == 0) i - 1 else i + 1
            val sum = 9 * src.gray(i) + 3 * (src.gray(j) + src.gray(i + nextRow)) + src.gray(j + nextRow)
            dst[y * 2 * side + x] = ((sum + 8) ushr 4).toByte()
        }
    }
}

// Suppress alternating bright/dark display pixels while preserving finder edges.
private fun smooth(src: ByteArray, row: Int, w: Int, h: Int, step: Int, dst: ByteArray) {
    for (y in 0 until h) {
        for (x in 0 until w) {
            val i = (y * row + x) * step
            if (x == 0 || y == 0 || x == w - 1 || y == h - 1) {
                dst[y * w + x] = src[i]
                continue
            }
            val edges = src.gray(i - 1) + src.gray(i + 1) + src.gray(i - row) + src.gray(i + row)
            val corners = src.gray(i - row - 1) + src.gray(i - row + 1) +
                src.gray(i + row - 1) + src.gray(i + row + 1)
            dst[y * w + x] = ((4 * src.gray(i) + 2 * edges + corners + 8) ushr 4).toByte()
        }
    }
}

private fun shrink(data: ByteArray, w: Int, h: Int) {
    var out = 0
    for (y in 0 until h / 2) for (x in 0 until w / 2) {
        val i = 2 * (y * w + x)
        val sum = data.gray(i) + data.gray(i + 1) + data.gray(i + w) + data.gray(i + w + 1)
        data[out++] = ((sum + 2) ushr 2).toByte()
    }
}

// Improve low-contrast displays locally so that surrounding text and glare
// elsewhere in the photo do not determine the threshold inside the code.
private fun stretch(src: ByteArray, w: Int, h: Int, dst: ByteArray) {
    for (top in 0 until h step 8) for (left in 0 until w step 8) {
        var lo = 255
        var hi = 0
        for (y in maxOf(0, top - 8) until minOf(h, top + 16) step 2) {
            for (x in maxOf(0, left - 8) until minOf(w, left + 16) step 2) {
                val gray = src.gray(y * w + x)
                lo = minOf(lo, gray)
                hi = maxOf(hi, gray)
            }
        }
        val mid = (lo + hi) / 2
        for (y in top until minOf(h, top + 8)) for (x in left until minOf(w, left + 8)) {
            val i = y * w + x
            dst[i] = (128 + 4 * (src.gray(i) - mid)).coerceIn(0, 255).toByte()
        }
    }
}
