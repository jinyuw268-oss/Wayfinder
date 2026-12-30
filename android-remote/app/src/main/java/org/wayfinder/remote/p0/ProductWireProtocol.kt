package org.wayfinder.remote.p0

private val editionProtocols = setOf(
    PRODUCT_DEVICE_PROTOCOL,
    P1_PAIR_SUBPROTOCOL, P2_READ_SUBPROTOCOL, P2_EVENT_SUBPROTOCOL, PRODUCT_STRICT_PREVIEW_SUBPROTOCOL, PRODUCT_STRICT_WRITE_SUBPROTOCOL,
    P3_SUBPROTOCOL, P3_FEED_STAGE, P4_CREDENTIAL_STAGE, PRODUCT_FIXED_DIAGNOSTIC_SUBPROTOCOL, REPLACE_NEW, REPLACE_OLD, RECOVER_DEVICE, PRODUCT_RECOVER_WEB_KEY,
)

internal fun productWireProtocol(requested: String?): String {
    if (requested == null || requested !in editionProtocols) {
        throw LoginFailure(FailureLabel.PROTOCOL_UNSUPPORTED)
    }
    return "wayfinder-product-" + requested.removePrefix("wayfinder-")
}
