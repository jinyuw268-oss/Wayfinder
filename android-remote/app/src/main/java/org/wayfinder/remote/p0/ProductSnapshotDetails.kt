package org.wayfinder.remote.p0

import java.time.Instant
import org.json.JSONObject

internal val productObjectActions = setOf(
    "device.revoke", "strict.check", "strict.pause", "strict.resume", "chain.update", "chain.test", "chain.edit", "proxy.select",
    "subscription.refresh", "exit.replaceSecret", PRODUCT_FEED_SECRET, PRODUCT_INVITE, PRODUCT_CONFIRM_INVITE,
)

internal data class ProductMember(val id: String, val label: String, val selected: Boolean)
internal data class ChainChoice(val id: String, val first: String, val last: String)
internal enum class PolicyEntryMode { WHITELIST, BLACKLIST }
internal data class ProductPolicySummary(
    val dnsHijack: Boolean, val fakeIP: Boolean, val enabledRules: Int, val enabledRewrites: Int,
    val entryMode: PolicyEntryMode,
)
internal enum class FeedHistoryResult { STAGED, KEPT_PREVIOUS, PUBLISHED }
internal enum class FeedFailure(val explanation: FailureLabel) {
    UNAVAILABLE(FailureLabel.FEED_UNAVAILABLE),
    INVALID_CANDIDATE(FailureLabel.FEED_INVALID),
    CONFLICT(FailureLabel.FEED_CONFLICT),
    STORAGE(FailureLabel.FEED_STORAGE),
}
internal data class FeedHistoryEntry(val at: Instant, val result: FeedHistoryResult, val reason: FeedFailure? = null)

/** The service reports a category, never a provider's raw response or address. */
internal fun JSONObject.feedFailure(): FeedFailure? = if (!has("reason")) null else when (opt("reason")) {
    "unavailable" -> FeedFailure.UNAVAILABLE
    "invalidCandidate" -> FeedFailure.INVALID_CANDIDATE
    "conflict" -> FeedFailure.CONFLICT
    "storage" -> FeedFailure.STORAGE
    else -> error("invalid subscription failure")
}
internal data class ProductPhone(val id: String, val alias: String, val self: Boolean, val canRevoke: Boolean)
internal data class ProductEvent(val at: Instant, val action: String, val revision: Long,
    val operationId: String?, val result: String?, val alias: String?)
internal data class ProductSnapshotDetails(
    val role: String? = null, val events: List<ProductEvent>? = null, val nextBefore: Long? = null,
    val phones: List<ProductPhone>? = null,
)
internal data class ProductRowDetails(
    val upBps: Long? = null, val downBps: Long? = null, val memoryBytes: Long? = null,
    val usedBytes: Long? = null, val totalBytes: Long? = null, val expiresAt: Instant? = null,
    val lastSuccess: Instant? = null, val hops: List<String> = emptyList(), val failedHop: Int? = null,
    val references: Long? = null, val members: List<ProductMember> = emptyList(),
    val kind: String? = null, val verifiedAt: Instant? = null,
    val sampledAt: Instant? = null, val memorySampledAt: Instant? = null,
    val actions: Set<String> = emptySet(),
    val refreshHistory: List<FeedHistoryEntry>? = null,
    val policy: ProductPolicySummary? = null,
    val homeAlias: String? = null,
    val online: Boolean? = null,
    val chainChoices: List<ChainChoice> = emptyList(),
    val guards: ProductGuards? = null,
    val panel: ProductPanelCheck? = null,
    /** Only opaque links to the separately authorized terminal list. Null means unknown. */
    val referrers: List<String>? = null,
)

internal fun productSnapshotKeys(action: P2Capability) = when(action) {
    P2Capability.OVERVIEW -> setOf("role","phones","events","nextBefore")
    else -> emptySet()
}
internal fun productRowKeys(
    action: P2Capability, evidence: Boolean = false, referrers: Boolean = false,
) = when(action) {
    P2Capability.OVERVIEW -> setOf("homeAlias","upBps","downBps","memoryBytes","sampledAt","memorySampledAt")
    P2Capability.HEALTH -> setOf("upBps","downBps","memoryBytes","sampledAt","memorySampledAt") +
        if (evidence) setOf("panelState", "panelCheckedAt") else emptySet()
    P2Capability.POLICY -> setOf("policy")
    P2Capability.PROXIES -> setOf("hops","failedHop","references","members","kind","verifiedAt","actions","chainChoices") +
        if (referrers) setOf("referrers") else emptySet()
    P2Capability.STRICT -> setOf("hops","failedHop","verifiedAt","kind","actions","online") +
        if (evidence) setOf("globalGuardHealthy", "residentGuard") else emptySet()
    P2Capability.SUBSCRIPTIONS -> setOf("usedBytes","totalBytes","expiresAt","lastSuccess","references","actions","refreshHistory")
    else -> emptySet()
}

private fun validDisplayText(value: String): Boolean =
    value.encodeToByteArray(throwOnInvalidSequence = true).size in 1..96 && value.trim() == value &&
        value.none { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() }

private fun JSONObject.textIfPresent(key:String):String? {
    if (!has(key)) return null
    val v = opt(key) as? String ?: error("expected string")
    require(validDisplayText(v))
    return v
}
private fun JSONObject.time(key:String, limit:Instant?=null):Instant? =
    textIfPresent(key)?.let { Instant.parse(it) }?.also {
        require(it.epochSecond in 0L..253402300799L && (limit == null || !it.isAfter(limit)))
    }
private fun JSONObject.countIfPresent(key:String):Long? {
    if (!has(key)) return null
    return when (val n=opt(key)) {
        is Int -> n.toLong()
        is Long -> n
        else -> error("expected count")
    }.also {require(it>=0)}
}
private fun JSONObject.flag(key:String) = opt(key) as? Boolean ?: error("expected flag")
private fun JSONObject.policySummary(): ProductPolicySummary? {
    if (!has("policy")) return null
    val policy = getJSONObject("policy")
    require(policy.keys().asSequence().toSet() ==
        setOf("dnsHijack", "fakeIP", "enabledRules", "enabledRewrites", "entryMode"))
    fun count(key: String) = requireNotNull(policy.countIfPresent(key)).also { require(it <= 50_000) }.toInt()
    val mode = when (policy.opt("entryMode")) {
        "whitelist" -> PolicyEntryMode.WHITELIST
        "blacklist" -> PolicyEntryMode.BLACKLIST
        else -> error("unknown policy entry mode")
    }
    return ProductPolicySummary(policy.flag("dnsHijack"), policy.flag("fakeIP"),
        count("enabledRules"), count("enabledRewrites"), mode)
}
private fun <T> JSONObject.items(key:String, max:Int, read:(JSONObject)->T):List<T>? {
    if (!has(key)) return null
    val values=getJSONArray(key)
    require(values.length() in 0..max)
    return (0 until values.length()).map{read(values.getJSONObject(it))}
}

private fun JSONObject.guards(): ProductGuards? {
    require(has("globalGuardHealthy") == has("residentGuard"))
    if (!has("globalGuardHealthy")) return null
    return ProductGuards(flag("globalGuardHealthy"), flag("residentGuard"))
}

private fun JSONObject.panel(at: Instant): ProductPanelCheck? {
    require(has("panelState") == has("panelCheckedAt"))
    if (!has("panelState")) return null
    val responding = when (textIfPresent("panelState")) {
        "responding" -> true
        "unverified" -> false
        else -> error("unknown panel state")
    }
    val stamp = requireNotNull(textIfPresent("panelCheckedAt"))
    require(utcProductTime.matches(stamp))
    return ProductPanelCheck(responding, requireNotNull(time("panelCheckedAt", at)))
}

private fun JSONObject.terminalReferences(count: Long?): List<String>? {
    if (!has("referrers")) return null
    val links = getJSONArray("referrers")
    require(links.length() in 0..64 && links.length().toLong() == count)
    val seen = HashSet<String>()
    return (0 until links.length()).map { i ->
        val id = links.opt(i) as? String ?: error("invalid terminal link")
        require(privateObjectId.matches(id) && id != "catalog" && seen.add(id))
        id
    }
}

internal fun readProductDetails(row:JSONObject, at:Instant):ProductRowDetails {
    val references = row.countIfPresent("references")
    val members = row.items("members",64){ m ->
        require(m.keys().asSequence().toSet()==setOf("id","label","selected"))
        val id = requireNotNull(m.textIfPresent("id"))
        require(privateObjectId.matches(id))
        ProductMember(id,requireNotNull(m.textIfPresent("label")),m.flag("selected"))
    }.orEmpty()
    require(members.map { it.id }.toSet().size == members.size && members.count { it.selected } <= 1)
    val hops = if (!row.has("hops")) emptyList() else row.getJSONArray("hops").let { v ->
        require(v.length() in 0..8)
        (0 until v.length()).map { i ->
            val alias = v.opt(i) as? String ?: error("invalid hop")
            require(validDisplayText(alias))
            alias
        }
    }
    val failed=row.countIfPresent("failedHop")?.also {require(it in 1L..hops.size.toLong())}
    val kind=row.textIfPresent("kind")
    require(kind == null || kind in setOf("group","chain","residential","node","pair"))
    if (kind == "pair") require((!row.has("hops") || hops.size == 2) && failed == null)
    val actions=if (!row.has("actions")) emptySet() else row.getJSONArray("actions").let { list ->
        require(list.length() in 0..32)
        val names=(0 until list.length()).map { index ->
            val name=list.opt(index) as? String ?: error("invalid capability")
            require(name.length in 1..64 && name.all { it.isLetterOrDigit() || it=='.' || it=='-' })
            name
        }
        require(names.distinct().size==names.size)
        names.toSet()
    }
    val choices = row.items("chainChoices", 16) { choice ->
        require(choice.keys().asSequence().toSet() == setOf("id", "first", "last"))
        val id = requireNotNull(choice.textIfPresent("id"))
        require(privateObjectId.matches(id) && id != row.opt("id"))
        ChainChoice(id, requireNotNull(choice.textIfPresent("first")), requireNotNull(choice.textIfPresent("last")))
    }
    if (choices != null) {
        require(kind == "chain" && "chain.edit" in actions && choices.isNotEmpty())
        require(choices.none { it.first == it.last || listOf(it.first, it.last) == hops })
        require(choices.distinctBy { it.id }.size == choices.size)
        require(choices.distinctBy { it.first to it.last }.size == choices.size)
    }
    val history = row.items("refreshHistory", 8) { event ->
        require(event.keys().asSequence().all { it in setOf("at", "result", "reason") })
        val stamp = requireNotNull(event.textIfPresent("at"))
        require(utcProductTime.matches(stamp))
        val time = Instant.parse(stamp)
        require(!time.isAfter(at) && time.epochSecond >= 0)
        val result = when (event.opt("result")) {
            "staged" -> FeedHistoryResult.STAGED
            "keptPrevious" -> FeedHistoryResult.KEPT_PREVIOUS
            "published" -> FeedHistoryResult.PUBLISHED
            else -> error("unrecognized refresh result")
        }
        require(!event.has("reason") || result == FeedHistoryResult.KEPT_PREVIOUS)
        FeedHistoryEntry(time, result, event.feedFailure())
    }
    if (history != null) require(history.isNotEmpty() && history.zipWithNext().all { (a, b) -> a.at >= b.at })
    return ProductRowDetails(row.countIfPresent("upBps"),row.countIfPresent("downBps"),
        row.countIfPresent("memoryBytes"),row.countIfPresent("usedBytes"),row.countIfPresent("totalBytes"),
        row.time("expiresAt"),row.time("lastSuccess",at),hops,failed?.toInt(),references,
        members,kind,row.time("verifiedAt",at),row.time("sampledAt",at),row.time("memorySampledAt",at),actions,history,
        row.policySummary(), row.textIfPresent("homeAlias"), if (row.has("online")) row.flag("online") else null,
        choices.orEmpty(), row.guards(), row.panel(at), row.terminalReferences(references))
}

private val utcProductTime = Regex("""[0-9]{4}-[0-9]{2}-[0-9]{2}T(?:[01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](?:\.[0-9]{1,9})?Z""")

internal fun readProductSnapshotDetails(data:JSONObject, at:Instant, before:Long?):ProductSnapshotDetails {
    val role=data.textIfPresent("role")
    require(role==null || role in setOf("viewer","maintainer","administrator"))
    val phones=data.items("phones",64) { m ->
        require(m.keys().asSequence().toSet()==setOf("id","alias","self","canRevoke"))
        val id=requireNotNull(m.textIfPresent("id"))
        require(fullDeviceId.matches(id))
        ProductPhone(id,requireNotNull(m.textIfPresent("alias")),m.flag("self"),m.flag("canRevoke"))
    }
    if (phones != null) require(phones.map { it.id }.distinct().size==phones.size && phones.count { it.self }<=1)
    val events=data.items("events",64) { e ->
        require(e.keys().asSequence().all { it in setOf("at","action","revision","operationId","result","alias") })
        val revision=requireNotNull(e.countIfPresent("revision"))
        require(revision>0 && (before==null || revision<before))
        ProductEvent(requireNotNull(e.time("at",at)),requireNotNull(e.textIfPresent("action")),revision,
            e.textIfPresent("operationId")?.also { require(privateObjectId.matches(it)) },
            e.textIfPresent("result"),e.textIfPresent("alias"))
    }
    val cursor=data.countIfPresent("nextBefore")
    // The service pages by decreasing audit revision, independently of the
    // configuration revision. A cursor must point to this page's oldest item.
    require(events.orEmpty().zipWithNext().all { (newer, older) -> newer.revision > older.revision })
    require(cursor==null || cursor==events?.lastOrNull()?.revision)
    return ProductSnapshotDetails(role,events?.sortedByDescending { it.at },cursor,phones)
}
