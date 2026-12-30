package org.wayfinder.remote.p0

import android.graphics.Bitmap
import android.util.JsonReader
import android.util.JsonToken
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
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

internal fun decodePairQr(bitmap:Bitmap):String{
    require(bitmap.width in 1..QR_IMAGE_LIMIT && bitmap.height in 1..QR_IMAGE_LIMIT)
    val image=if(bitmap.config==Bitmap.Config.HARDWARE) requireNotNull(bitmap.copy(Bitmap.Config.ARGB_8888,false)) else bitmap
    val argb=IntArray(image.width*image.height)
    try{
        image.getPixels(argb,0,image.width,0,0,image.width,image.height)
        val source=RGBLuminanceSource(image.width,image.height,argb)
        return readPairQrImage(BinaryBitmap(HybridBinarizer(source)))
    } finally {
        argb.fill(0)
        if(image!==bitmap)image.recycle()
    }
}

internal fun readPairQrImage(image: BinaryBitmap): String {
    val reader = QRCodeReader()
    val hints = mapOf(DecodeHintType.TRY_HARDER to true, DecodeHintType.CHARACTER_SET to "UTF-8")
    return try {
        reader.decode(image, hints).text
    } catch (_: ReaderException) {
        // On a clean, unrotated image the finder can miss a valid grid. Sample that same image directly.
        reader.decode(image, hints + (DecodeHintType.PURE_BARCODE to true)).text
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
