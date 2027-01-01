package org.wayfinder.remote.p0

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import java.io.File

/** Largest side the pairing QR reader accepts. */
internal const val QR_IMAGE_LIMIT = 2000

/** Decode size for a photo or picked image, within the reader limit and in the same shape. */
internal fun qrDecodeSize(width: Int, height: Int): Pair<Int, Int> {
    require(width in 1..24_000 && height in 1..24_000)
    val ratio = maxOf(width, height) / QR_IMAGE_LIMIT.toDouble()
    if (ratio <= 1.0) return width to height
    return (width / ratio).toInt().coerceAtLeast(1) to (height / ratio).toInt().coerceAtLeast(1)
}

internal fun decodeQrImage(source: ImageDecoder.Source): Bitmap = ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
    val (width, height) = qrDecodeSize(info.size.width, info.size.height)
    if (width != info.size.width || height != info.size.height) decoder.setTargetSize(width, height)
    decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
}

/** Clean up just the old camera cache on upgrade. Live scanning never writes a photo. */
internal fun discardLegacyPairingPhoto(context: Context) {
    File(context.cacheDir, "pairing/capture.jpg").delete()
}
