package org.wayfinder.remote.p0

import java.time.Duration
import java.time.Instant
import org.json.JSONArray
import org.json.JSONObject

internal const val P2_READ_SUBPROTOCOL = "wayfinder-read-v1.1"
private val p2ID = Regex("[A-Za-z0-9_-]{1,64}")
private val p2States = setOf("unknown", "ready", "blocked", "paused", "guardOnly", "ok", "stale", "error", "available", "unavailable", "degraded")
private val p2ReadActions = setOf(
    P2Capability.OVERVIEW, P2Capability.HEALTH, P2Capability.PROXIES, P2Capability.STRICT, P2Capability.SUBSCRIPTIONS,
    P2Capability.POLICY,
)

internal data class P2Row(
    val id: String, val alias: String, val state: String, val lastChecked: Instant?,
    val latencyMs: Long?, val count: Long?, val guardHealthy: Boolean?,
    val details: ProductRowDetails = ProductRowDetails(),
)

internal data class P2ReadSnapshot(
    val action: P2Capability, val revision: Long, val at: Instant, val rows: List<P2Row>,
    val productGrants: ProductGrants = ProductGrants(),
    val details: ProductSnapshotDetails = ProductSnapshotDetails(),
    /** Management protocol minor version the router answered with. */
    val protocolMinor: Int = 1,
)

internal data class ProductGrants(
    val maintenance: Boolean = false, val feed: Boolean = false,
    val credential: Boolean = false, val strictPreview: Boolean = false,
    val strictCatalog: Boolean = false, val strictWrite: Boolean = false,
    val snapshotDetails: Boolean = false, val actions: Set<String> = emptySet(),
    val snapshotEvidence: Boolean = false,
    val snapshotReferences: Boolean = false,
) {
    fun offersEvidence(action: P2Capability, target: String) = snapshotDetails && snapshotEvidence &&
        target == "catalog" && action.supportsEvidence()

    fun offersReferences(action: P2Capability, target: String) =
        snapshotDetails && snapshotReferences && action == P2Capability.PROXIES && target == "catalog"

    companion object {
        fun fromAdvertised(names: Set<String>): ProductGrants {
            val maintenance = "maintenance.authorized" in names
            return ProductGrants(maintenance, maintenance && "subscription.stageRefresh" in names,
                maintenance && ("credential.stage" in names || P4_CREDENTIAL_CAP in names), PRODUCT_STRICT_PREVIEW_ACTION in names,
                PRODUCT_STRICT_PREVIEW_ACTION in names && PRODUCT_STRICT_CATALOG_ACTION in names,
                PRODUCT_STRICT_PREVIEW_ACTION in names && PRODUCT_STRICT_CATALOG_ACTION in names &&
                    PRODUCT_STRICT_WRITE_CAPABILITY in names,
                "snapshot.details" in names, names.intersect(productObjectActions),
                "snapshot.details" in names && "snapshot.evidence" in names,
                "snapshot.details" in names && "snapshot.references" in names &&
                    P2Capability.STRICT.wire in names && P2Capability.PROXIES.wire in names)
        }
    }
}

private fun P2Capability.supportsEvidence() = this == P2Capability.HEALTH || this == P2Capability.STRICT

internal fun requestP2Read(
    action: P2Capability, target: String, request: String, details: Boolean = false, evidence: Boolean = false,
    referrers: Boolean = false,
): JSONObject {
    require(action in p2ReadActions && p2ID.matches(target) && p2ID.matches(request))
    require(!details || target == "catalog")
    require(action != P2Capability.POLICY || details)
    require(!evidence || details && action.supportsEvidence())
    require(!referrers || details && action == P2Capability.PROXIES)
    return JSONObject().put("requestId", request).put("action", action.wire).put("targetId", target)
        .also { if (details) it.put("details", true) }
        .also { if (evidence) it.put("evidence", true) }
        .also { if (referrers) it.put("referrers", true) }
}

internal fun availableP2Read(major: Int, minor: Int, capabilities: JSONArray): P2Capabilities {
    require(major == 1 && minor >= 1 && capabilities.length() in 1..32)
    val present = (0 until capabilities.length()).map { index ->
        (capabilities.opt(index) as? String)?.also { require(it.length in 1..64) } ?: error("invalid capability")
    }
    require(present.size == present.toSet().size)
    return P2Capabilities.from(major, minor, present)
}

/** Minor versions only add features, so a channel is open when it lists what it serves. */
internal fun channelOffers(ready: JSONObject, vararg required: String): Boolean {
    if (ready.getInt("protocolMajor") != 1 || ready.getInt("protocolMinor") < 1) return false
    val list = ready.getJSONArray("capabilities")
    if (list.length() !in 1..32) return false
    val names = (0 until list.length()).map { list.opt(it) as? String ?: return false }
    return names.size == names.toSet().size && required.all { it in names }
}

@JvmOverloads
internal fun readP2Snapshot(
    wire: JSONObject, action: P2Capability, expected: String, now: Instant,
    detailed: Boolean = false, before: Long? = null, evidence: Boolean = false,
    referrers: Boolean = false,
): P2ReadSnapshot {
    require(action in p2ReadActions && wire.opt("requestId") == expected)
    require(!evidence || detailed && action.supportsEvidence() && before == null)
    require(!referrers || detailed && action == P2Capability.PROXIES && before == null)
    if (wire.opt("status") != "ok" || wire.has("error")) {
        throw when (wire.opt("error")) {
            "denied" -> LoginFailure(FailureLabel.OBJECT_DENIED, FailureKind.DENIED)
            "unsupported" -> LoginFailure(FailureLabel.READ_UNAVAILABLE, FailureKind.UNSUPPORTED)
            else -> LoginFailure(FailureLabel.READ_UNVERIFIED)
        }
    }
    require(wire.keys().asSequence().toSet() == setOf("requestId", "status", "data"))
    val data = wire.getJSONObject("data")
    val fields = setOf("protocolMajor", "protocolMinor", "revision", "snapshotAt", "rows")
    val received = data.keys().asSequence().toSet()
    require(received.containsAll(fields) && (received == fields ||
        detailed && (received - fields).all { it in productSnapshotKeys(action) }))
    val minor = data.longValue("protocolMinor")
    require(data.longValue("protocolMajor") == 1L && minor in 1L..Int.MAX_VALUE.toLong())
    val revision = data.longValue("revision")
    require(revision > 0L)
    val at = Instant.parse(data.textValue("snapshotAt"))
    if (at.isAfter(now.plusSeconds(10)) || at.isBefore(now.minusSeconds(300))) throw clockFailure(Duration.between(now, at))
    val rows = data.getJSONArray("rows")
    require(rows.length() in 0..64)
    if (action == P2Capability.POLICY) require(detailed && before == null && rows.length() <= 1)
    val seen = HashSet<String>()
    val known = setOf("id", "alias", "state", "lastChecked", "latencyMs", "nodeCount", "guardHealthy")
    val allowed = if (detailed) known + productRowKeys(action, evidence, referrers) else known
    val entries = (0 until rows.length()).map { i ->
        val row = rows.getJSONObject(i)
        require(row.keys().asSequence().all { it in allowed })
        val id = row.textValue("id")
        val name = row.textValue("alias")
        val state = row.textValue("state")
        if (action == P2Capability.POLICY) require(state == "unknown" && !row.has("lastChecked"))
        require(p2ID.matches(id) && seen.add(id) && name.toByteArray(Charsets.UTF_8).size in 1..96 &&
            name.trim()==name && name.none { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() } &&
            state in p2States)
        val observed = if (row.has("lastChecked")) Instant.parse(row.textValue("lastChecked")) else null
        require(observed == null || !observed.isAfter(at))
        val latency = if (row.has("latencyMs")) row.longValue("latencyMs") else null
        val count = if (row.has("nodeCount")) row.longValue("nodeCount") else null
        val guard = if (row.has("guardHealthy")) row.opt("guardHealthy") as? Boolean ?: error("invalid guard") else null
        require(latency == null || action == P2Capability.PROXIES && observed != null && latency in 1L..120000L)
        require(count == null || action == P2Capability.SUBSCRIPTIONS && count in 0L..50000L)
        require(guard == null || action == P2Capability.STRICT && observed != null)
        require(state != "ready" || action != P2Capability.STRICT || guard == true)
        val details = if (detailed) readProductDetails(row, at) else ProductRowDetails()
        require(details.kind != "pair" || action == P2Capability.STRICT)
        require(details.guards == null || guard != null && details.guards.intact == guard)
        P2Row(id,name,state,observed,latency,count,guard,details)
    }
    require(entries.mapNotNull { it.details.homeAlias }.distinct().size <= 1)
    return P2ReadSnapshot(action,revision,at,entries,
        details = if (detailed) readProductSnapshotDetails(data, at, before) else ProductSnapshotDetails(),
        protocolMinor = minor.toInt())
}

private fun JSONObject.textValue(key: String): String = opt(key) as? String ?: error("expected text")
private fun JSONObject.longValue(key: String): Long = when (val value = opt(key)) {
    is Int -> value.toLong()
    is Long -> value
    else -> error("expected integer")
}
