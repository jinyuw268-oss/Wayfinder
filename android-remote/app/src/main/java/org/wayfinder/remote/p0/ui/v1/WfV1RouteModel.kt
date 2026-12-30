package org.wayfinder.remote.p0.ui.v1

import java.text.Normalizer
import java.time.Instant
import org.wayfinder.remote.p0.P2Capability
import org.wayfinder.remote.p0.P2ReadSnapshot
import org.wayfinder.remote.p0.P2Row
import org.wayfinder.remote.p0.ProductStrictCatalogResult
import org.wayfinder.remote.p0.ProductStrictChoice

// The ordinal belongs to this authorized catalog. It is never sent as an identifier.
private fun comparisonKey(value: String) = Normalizer.normalize(value.trim(), Normalizer.Form.NFC)

internal fun wfAliasOrdinal(names: List<Pair<String, String>>, id: String): Int? {
    val alias = names.singleOrNull { it.first == id }?.second ?: return null
    val same = names.filter { comparisonKey(it.second) == comparisonKey(alias) }.map { it.first }.sorted()
    return if (same.size > 1) same.indexOf(id) + 1 else null
}

/** An alias may already contain the same separator as the localized ordinal. */
internal inline fun wfAliasCaption(
    value: String, number: Int?, numbered: (String, Int) -> String, literal: (String) -> String,
): String {
    val name = wfIsolated(value)
    return when {
        number != null -> numbered(name, number)
        '·' in comparisonKey(value) -> literal(name)
        else -> name
    }
}

internal fun wfExitNames(catalog: ProductStrictCatalogResult): List<Pair<String, String>> =
    catalog.choices.map { it.id to it.label } + listOfNotNull(catalog.activeLabel?.let { catalog.active to it })

internal fun P2ReadSnapshot.wfRowOrdinal(target: String): Int? =
    wfAliasOrdinal(rows.map { it.id to it.alias }, target)

/** Display only. Use the full authorized lists, including entries hidden by the current filter. */
internal data class WfStrictOrdinals(val target: Int? = null, val before: Int? = null, val after: Int? = null)

internal fun wfStrictOrdinals(
    terminals: P2ReadSnapshot, catalog: ProductStrictCatalogResult, selected: String,
): WfStrictOrdinals {
    val names = wfExitNames(catalog)
    return WfStrictOrdinals(terminals.wfRowOrdinal(catalog.target),
        wfAliasOrdinal(names, catalog.active), wfAliasOrdinal(names, selected))
}

internal fun wfAliasMatches(alias: String, query: String): Boolean =
    comparisonKey(alias).contains(comparisonKey(query), ignoreCase = true)

/** Resolve the entire set or show only the original count. A name is never a join key. */
internal fun wfReferringTerminals(
    row: P2Row, routes: P2ReadSnapshot, strict: P2ReadSnapshot?, now: Instant, live: Boolean,
): List<P2Row>? {
    val paths = wfV1Current(routes, P2Capability.PROXIES, live, now) ?: return null
    val terminals = wfV1Current(strict, P2Capability.STRICT, live, now) ?: return null
    if (paths.revision != terminals.revision || paths.at > now || terminals.at > now ||
        !paths.productGrants.offersReferences(paths.action, "catalog") ||
        !terminals.productGrants.snapshotDetails || !terminals.productGrants.snapshotReferences ||
        paths.rows.singleOrNull { it.id == row.id } != row) return null
    val links = row.details.referrers ?: return null
    if (row.details.references != links.size.toLong() || links.distinct().size != links.size) return null
    return links.map { id -> terminals.rows.singleOrNull { it.id == id } ?: return null }
}

/** Preview permission does not imply that a signed trial is available. */
internal data class WfExitGroups(
    val approved: List<ProductStrictChoice>, val previewOnly: List<ProductStrictChoice>,
)

internal fun wfTrialListed(catalog: ProductStrictCatalogResult, choice: ProductStrictChoice): Boolean =
    choice in catalog.choices && choice.id in catalog.writableChoices &&
        !catalog.activeLabel.isNullOrBlank() && choice.label.isNotBlank() &&
        comparisonKey(choice.label) != comparisonKey(catalog.activeLabel)

internal fun wfExitGroups(catalog: ProductStrictCatalogResult, canWrite: Boolean, query: String): WfExitGroups {
    val shown = catalog.choices.filter { wfAliasMatches(it.label, query) }
    if (!canWrite) return WfExitGroups(shown, emptyList())
    val (approved, limited) = shown.partition { wfTrialListed(catalog, it) }
    return WfExitGroups(approved, limited)
}

internal fun wfRouteTarget(snapshot: P2ReadSnapshot?, selectedId: String?, now: Instant, live: Boolean): P2Row? {
    val packet = wfV1Current(snapshot, P2Capability.STRICT, live, now) ?: return null
    if (packet.at > now) return null
    // A vanished selection must never silently retarget the user to another terminal.
    return if (selectedId == null) packet.rows.singleOrNull() else packet.rows.singleOrNull { it.id == selectedId }
}
