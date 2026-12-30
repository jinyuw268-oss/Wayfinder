package org.wayfinder.remote.p0

import java.time.Instant

/** Only constructed from a still-current, correlated observation; never inferred from passive data. */
internal data class ProductDiagnosticResult(val delayMs: Int, val sampledAt: Instant)
