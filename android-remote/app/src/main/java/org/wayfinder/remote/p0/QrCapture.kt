package org.wayfinder.remote.p0

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import androidx.core.content.FileProvider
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

/**
 * The full-size pairing photo the camera app writes. It stays in the private cache only until it
 * has been read, and the file name is fixed so that a leftover is always replaced or removed.
 */
internal object QrCapture {
    fun file(context: Context) = File(File(context.cacheDir, "pairing"), "capture.jpg")

    fun prepare(context: Context): Uri {
        val photo = file(context)
        photo.parentFile?.mkdirs()
        photo.delete()
        return FileProvider.getUriForFile(context, context.packageName + ".pairing", photo)
    }

    fun discard(context: Context) {
        file(context).delete()
    }
}
