package org.wayfinder.remote.p0

import java.io.IOException
import java.time.Duration
import java.time.Instant
import org.json.JSONObject

internal const val P2_EVENT_SUBPROTOCOL = "wayfinder-events-v1.1"
internal const val EVENT_SUBSCRIBE = "events.subscribe"

internal data class P2WireEvent(
    val epoch:String,
    val sequence:Long,
    val at:Instant,
    val kind:String,
    val snapshot:P2ReadSnapshot?,
)

internal fun readWatchMessage(wire:JSONObject,id:String,topic:P2Capability,now:Instant):P2WireEvent {
    require(wire.keys().asSequence().all{it in setOf("requestId","kind","topic","epoch","sequence","snapshotAt","data")})
    require(wire.opt("requestId")==id && wire.opt("topic")==topic.wire)
    val epoch=wire.opt("epoch") as? String ?: error("event epoch missing")
    require(epoch.matches(Regex("[A-Za-z0-9_-]{16,64}")))
    val sequence=when(val v=wire.opt("sequence")){is Int->v.toLong();is Long->v;else->error("invalid event sequence")}
    require(sequence>=0 && sequence<Long.MAX_VALUE)
    val at=Instant.parse(wire.opt("snapshotAt") as? String ?: error("event timestamp missing"))
    if (at.isAfter(now.plusSeconds(10)) || at.isBefore(now.minusSeconds(300))) throw clockFailure(Duration.between(now, at))
    val kind=wire.opt("kind") as? String ?: error("event kind missing")
    val data=when(kind){
        "snapshot","resync"->readP2Snapshot(
            JSONObject().put("requestId",id).put("status","ok").put("data",wire.getJSONObject("data")),topic,id,now,
        ).also{require(it.at.epochSecond==at.epochSecond)}
        "heartbeat"->{require(!wire.has("data"));null}
        else->error("unknown event kind")
    }
    return P2WireEvent(epoch,sequence,at,kind,data)
}

internal enum class P2WatchStop { RESYNC, DISCONNECTED, CANCELLED, UNSUPPORTED, WINDOW_COMPLETE }

/** A normal stream ends after 20 seconds or 20 updates, following a full first snapshot. */
internal fun watchEnd(error: IOException, cursor: P2Cursor?, elapsedMs: Long): P2WatchStop =
    if (error is TlsPeerClosed && cursor != null && (cursor.sequence >= 20 || elapsedMs >= 20_000))
        P2WatchStop.WINDOW_COMPLETE else P2WatchStop.DISCONNECTED
