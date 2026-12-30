package org.wayfinder.remote.p0

import android.util.JsonReader
import android.util.JsonToken
import java.io.StringReader
import org.json.JSONArray
import org.json.JSONObject

private const val P4_JSON_ITEMS = 32
private const val P4_JSON_DEPTH = 6
private val p4JsonInteger = Regex("0|[1-9][0-9]{0,18}")

/** Controlled maintenance and credential receipts use only
 * ASCII object names, identifiers, timestamps, integral numbers and enums.
 * No escaped display text is part of either reply. Taking the canonical
 * subset avoids JsonReader's acceptance of some non-JSON string escapes.
 * A streaming read checks each name before a map can collapse it.
 */
internal fun readP4CredentialJson(frame: ByteArray): JSONObject =
    readAsciiReceipt(frame, FailureLabel.CREDENTIAL_REPLY)

internal fun readMaintenanceJson(frame: ByteArray): JSONObject =
    readAsciiReceipt(frame, FailureLabel.MAINTENANCE_REPLY)

private fun readAsciiReceipt(frame: ByteArray, failure: FailureLabel): JSONObject = try {
    require(frame.size in 1..MAX_FRAME && isCanonicalP4JsonText(frame))
    readBoundedReceipt(String(frame, Charsets.US_ASCII))
} catch (_: Exception) {
    throw LoginFailure(failure)
} finally {
    frame.fill(0)
}

// Feed labels and new phone aliases can contain UTF-8. Retain the streaming bounds and duplicate-name checks.
internal fun readFeedStageJson(frame: ByteArray): JSONObject =
    readDisplayReceipt(frame, FailureLabel.FEED_REPLY)

internal fun readInviteJson(frame: ByteArray): JSONObject =
    readDisplayReceipt(frame, FailureLabel.INVITE_REPLY)

private fun readDisplayReceipt(frame: ByteArray, failure: FailureLabel): JSONObject = try {
    require(frame.size in 1..MAX_FRAME)
    val text = frame.decodeToString(throwOnInvalidSequence = true)
    var quoted = false
    var escaped = false
    for (c in text) {
        when {
            escaped -> {
                require(c in "\"\\/bfnrtu")
                escaped = false
            }
            c == '"' -> quoted = !quoted
            quoted && c == '\\' -> escaped = true
            quoted -> require(c >= ' ')
            else -> require(c in " \t\r\n0123456789{}[]:,truefalsn")
        }
    }
    require(!quoted && !escaped)
    readBoundedReceipt(text)
} catch (_: Exception) {
    throw LoginFailure(failure)
} finally {
    frame.fill(0)
}

private fun readBoundedReceipt(text: String): JSONObject =
    JsonReader(StringReader(text)).use { reader ->
        reader.isLenient = false
        val result = reader.p4Object(0)
        require(reader.peek() == JsonToken.END_DOCUMENT)
        result
    }

private fun isCanonicalP4JsonText(frame: ByteArray): Boolean {
    var quoted = false
    for (byte in frame) {
        val c = byte.toInt() and 0xff
        when {
            c == 0x22 -> quoted = !quoted
            c == 0x5c -> return false
            c in 0x41..0x5a && !quoted -> return false // no upper-case literal or exponent
            c in 0x20..0x7e -> Unit
            !quoted && (c == 0x09 || c == 0x0a || c == 0x0d) -> Unit
            else -> return false
        }
    }
    return !quoted
}

private fun JsonReader.p4Object(depth: Int): JSONObject {
    require(depth <= P4_JSON_DEPTH)
    beginObject()
    val obj = JSONObject()
    while (hasNext()) {
        require(obj.length() < P4_JSON_ITEMS)
        val name = nextName()
        require(!obj.has(name))
        obj.put(name,p4Value(depth+1))
    }
    endObject()
    return obj
}

private fun JsonReader.p4Value(depth: Int): Any {
    require(depth <= P4_JSON_DEPTH)
    return when (peek()) {
        JsonToken.BEGIN_OBJECT -> p4Object(depth)
        JsonToken.BEGIN_ARRAY -> {
            val arr = JSONArray()
            beginArray()
            while (hasNext()) {
                require(arr.length() < P4_JSON_ITEMS)
                arr.put(p4Value(depth+1))
            }
            endArray()
            arr
        }
        JsonToken.STRING -> nextString()
        JsonToken.BOOLEAN -> nextBoolean()
        JsonToken.NULL -> {
            nextNull()
            JSONObject.NULL
        }
        JsonToken.NUMBER -> {
            val value = nextString()
            require(p4JsonInteger.matches(value))
            requireNotNull(value.toLongOrNull())
        }
        else -> error("invalid credential response")
    }
}
