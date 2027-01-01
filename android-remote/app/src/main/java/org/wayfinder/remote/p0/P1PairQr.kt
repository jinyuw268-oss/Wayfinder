package org.wayfinder.remote.p0

import android.graphics.Bitmap
import android.util.JsonReader
import android.util.JsonToken
import com.google.zxing.NotFoundException
import java.io.StringReader
import java.net.URI
import java.time.Instant
import org.json.JSONObject

private const val PAIR_QR_PREFIX="WAYFINDER-PAIR/1:"
private val pairQrKeys=setOf("origin","issuer","router","pin","invitation","expiresAt")

/** Encode only the fields the new phone already accepts from an in-person pairing QR. */
internal fun invitePairingText(binding: Binding, code: String, expires: Instant, now: Instant): String {
    val text = PAIR_QR_PREFIX + JSONObject().put("origin", binding.origin.toString()).put("issuer", binding.issuer.toString())
        .put("router", binding.routerId).put("pin", binding.pin).put("invitation", code).put("expiresAt", expires.toString())
    require(parseQrPairing(text, now).binding == binding)
    return text
}

internal class QrPairing(val binding:Binding,val invitation:String,val expires:Instant){
    override fun toString():String="[private local pairing profile]"
}

internal fun decodePairQr(bitmap: Bitmap): String {
    val width = bitmap.width
    val height = bitmap.height
    require(width in 1..QR_IMAGE_LIMIT && height in 1..QR_IMAGE_LIMIT)
    val image = if (bitmap.config == Bitmap.Config.HARDWARE)
        requireNotNull(bitmap.copy(Bitmap.Config.ARGB_8888, false)) else bitmap
    // Decode photo strips into the same luminance representation as a preview.
    // Avoid retaining a second full-size ARGB copy alongside the source bitmap.
    val argb = IntArray(width * minOf(height, 32))
    val luma = ByteArray(width * height)
    try {
        for (top in 0 until height step 32) {
            val rows = minOf(32, height - top)
            image.getPixels(argb, 0, width, 0, top, width, rows)
            for (i in 0 until rows * width) {
                val pixel = argb[i]
                val gray = (pixel ushr 16 and 255) + 2 * (pixel ushr 8 and 255) + (pixel and 255)
                luma[top * width + i] = (gray ushr 2).toByte()
            }
        }
        return decodeQrLuma(luma, width, height) ?: throw NotFoundException.getNotFoundInstance()
    } finally {
        luma.fill(0)
        argb.fill(0)
        if (image !== bitmap) image.recycle()
    }
}

/** Only a structurally valid invitation can be reported as expired. */
internal class ExpiredPairQr : IllegalArgumentException()

internal fun parseQrPairing(value:String,now:Instant):QrPairing{
    require(value.startsWith(PAIR_QR_PREFIX) && value.length in 64..1600)
    val decoded=mutableMapOf<String,String>()
    JsonReader(StringReader(value.removePrefix(PAIR_QR_PREFIX))).use { r->
        r.isLenient=false
        r.beginObject()
        while(r.hasNext()){
            val tag=r.nextName()
            require(tag in pairQrKeys && tag !in decoded && r.peek()==JsonToken.STRING)
            val text=r.nextString()
            require(text.length in 1..220)
            decoded[tag]=text
        }
        r.endObject()
        require(r.peek()==JsonToken.END_DOCUMENT && decoded.keys==pairQrKeys)
    }
    val origin=URI(decoded.getValue("origin"))
    val issuer=URI(decoded.getValue("issuer"))
    // QR only contains exact HTTPS origins, not OAuth endpoint paths,
    // redirect instructions, embedded credentials or extra capabilities.
    require((origin.rawPath.isNullOrEmpty() || origin.rawPath=="/") &&
        (issuer.rawPath.isNullOrEmpty() || issuer.rawPath=="/"))
    val binding=Binding(origin,issuer,decoded.getValue("router"),decoded.getValue("pin"))
    val code=decoded.getValue("invitation")
    val expires=Instant.parse(decoded.getValue("expiresAt"))
    require(validInvitation(code) && !expires.isAfter(now.plusSeconds(130)))
    if (!expires.isAfter(now)) throw ExpiredPairQr()
    return QrPairing(binding,code,expires)
}
