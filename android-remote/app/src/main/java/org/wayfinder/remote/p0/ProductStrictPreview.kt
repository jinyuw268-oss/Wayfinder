package org.wayfinder.remote.p0

import org.json.JSONObject

internal const val PRODUCT_STRICT_PREVIEW_SUBPROTOCOL = "wayfinder-strict-preview-v1.1"
internal const val PRODUCT_STRICT_PREVIEW_ACTION = "strict.inspectExit"
private val approvedPreviewID = Regex("^[A-Za-z0-9_-]{1,64}$")

internal data class ProductStrictPreviewRequest(val target: String, val choice: String, val revision: Long) {
    fun valid() = target != "catalog" && approvedPreviewID.matches(target) &&
        approvedPreviewID.matches(choice) && revision > 0
}

internal data class ProductStrictPreviewResult(
    val target: String, val before: String, val after: String, val revision: Long, val requiredHops: Int,
) {
    fun validFor(req: ProductStrictPreviewRequest) = req.valid() && target == req.target &&
        before != after && approvedPreviewID.matches(before) && after == req.choice &&
        revision == req.revision && requiredHops in 1..2

    fun matches(catalog: ProductStrictCatalogResult): Boolean = validFor(
        ProductStrictPreviewRequest(catalog.target, after, catalog.revision),
    ) && before == catalog.active && requiredHops == catalog.requiredHops &&
        catalog.choices.any { it.id == after }
}

internal const val PRODUCT_STRICT_CATALOG_ACTION = "strict.listExitChoices"

internal data class ProductStrictCatalogRequest(val target: String, val revision: Long) {
    fun valid() = target != "catalog" && approvedPreviewID.matches(target) && revision > 0
}

internal data class ProductStrictChoice(val id: String, val label: String) {
    fun valid() = approvedPreviewID.matches(id) && label.isNotBlank() &&
        label.toByteArray(Charsets.UTF_8).size <= 120 && label.codePoints().allMatch {
            Character.isLetterOrDigit(it) || (it <= Char.MAX_VALUE.code && it.toChar() in " -_·()（）")
        }
}

internal data class ProductStrictCatalogResult(
    val target: String, val revision: Long, val active: String, val requiredHops: Int,
    val choices: List<ProductStrictChoice>, val activeLabel: String? = null,
    val writableChoices: Set<String> = emptySet(),
) {
    fun validFor(req: ProductStrictCatalogRequest) = req.valid() && target == req.target &&
        revision == req.revision && approvedPreviewID.matches(active) && requiredHops in 1..2 &&
        (activeLabel == null || ProductStrictChoice(active, activeLabel).valid()) &&
        choices.size in 1..16 && choices.distinctBy { it.id }.size == choices.size &&
        choices.all { it.id != active && it.valid() } && writableChoices.all { id -> choices.any { it.id == id } }
}

internal fun readProductStrictCatalog(
    frame: JSONObject, id: String, req: ProductStrictCatalogRequest,
): ProductStrictCatalogResult {
    val frameFields = setOf("requestId", "status", "choices")
    val fields = frame.keys().asSequence().toSet()
    require(approvedPreviewID.matches(id) && (fields == frameFields || fields == frameFields + "writableChoices"))
    require(frame.opt("requestId") == id && frame.opt("status") == "readOnly")
    val body = frame.getJSONObject("choices")
    val known = setOf("target", "revision", "active", "requiredHops", "approved")
    val present = body.keys().asSequence().toSet()
    require(present == known || present == known + "activeLabel")
    val approved = body.getJSONArray("approved")
    require(approved.length() in 1..16)
    val choices = (0 until approved.length()).map { i ->
        val choice = approved.getJSONObject(i)
        require(choice.keys().asSequence().toSet() == setOf("id", "label"))
        ProductStrictChoice(choice.previewString("id"), choice.previewString("label"))
    }
    val hops = body.previewInteger("requiredHops")
    require(hops in 1..2)
    val writable = if ("writableChoices" in fields) {
        val array = frame.getJSONArray("writableChoices")
        require(array.length() in 1..16)
        (0 until array.length()).map { array.opt(it) as? String ?: error("invalid writable choice") }.toSet()
            .also { require(it.size == array.length()) }
    } else emptySet()
    return ProductStrictCatalogResult(
        body.previewString("target"), body.previewInteger("revision"), body.previewString("active"),
        hops.toInt(), choices, if ("activeLabel" in present) body.previewString("activeLabel") else null, writable,
    ).also { require(it.validFor(req)) }
}

private fun JSONObject.previewString(key: String) = opt(key) as? String ?: error("invalid preview field")
private fun JSONObject.previewInteger(key: String): Long = when (val value = opt(key)) {
    is Int -> value.toLong()
    is Long -> value
    else -> error("invalid preview integer")
}

/** A read-only router response, never a confirmation, reservation, or write ticket. */
internal fun readProductStrictPreview(
    frame: JSONObject, id: String, req: ProductStrictPreviewRequest,
): ProductStrictPreviewResult {
    require(approvedPreviewID.matches(id) && frame.keys().asSequence().toSet() == setOf("requestId", "status", "preview"))
    require(frame.opt("requestId") == id && frame.opt("status") == "readOnly")
    val json = frame.getJSONObject("preview")
    require(json.keys().asSequence().toSet() == setOf("target", "before", "after", "revision", "requiredHops"))
    val hops = json.previewInteger("requiredHops")
    require(hops in 1..2)
    return ProductStrictPreviewResult(json.previewString("target"), json.previewString("before"),
        json.previewString("after"), json.previewInteger("revision"), hops.toInt())
        .also { require(it.validFor(req)) }
}
