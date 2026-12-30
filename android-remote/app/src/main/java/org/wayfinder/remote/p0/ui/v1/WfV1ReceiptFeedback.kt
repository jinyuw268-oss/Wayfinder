package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import org.wayfinder.remote.p0.P3Outcome
import org.wayfinder.remote.p0.P3Reference
import org.wayfinder.remote.p0.ProductWriteReply
import org.wayfinder.remote.p0.privateObjectId

/**
 * Main thread only. Arm synchronously at the authorized dispatch site, never
 * from a recomposition, reconnect, query or clock tick. One final pulse per
 * operation. No reference, outcome or operation name is stored in this gate.
 */
internal class WfV1ReceiptFeedback(
    private val active: () -> Boolean,
    private val emit: (HapticFeedbackType) -> Unit,
) {
    private var signal: WfV1Feedback? = null
    private var retired = false

    fun arm() {
        if (!retired && signal == null && active()) signal = WfV1Feedback(emit)
    }

    fun observe(reference: P3Reference, reply: P3Outcome?) {
        if (active()) signal?.receipt(reference, reply)
    }

    fun observe(operation: String, reply: ProductWriteReply.Receipt?) {
        if (active()) signal?.receipt(operation, reply)
    }

    fun retire() {
        retired = true
        signal?.retire()
        signal = null
    }
}

@Composable
private fun rememberReceiptGate(identity: Any?, blocked: Boolean): WfV1ReceiptFeedback {
    val haptics = LocalHapticFeedback.current
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    val gate = remember(identity, blocked, epoch, haptics) {
        WfV1ReceiptFeedback({ !blocked && foreground.current(epoch) }, haptics::performHapticFeedback)
    }
    DisposableEffect(gate) { onDispose { gate.retire() } }
    return gate
}

@Composable
internal fun rememberWfV1MaintenanceFeedback(
    reference: P3Reference?,
    receipt: P3Outcome?,
    blocked: Boolean = false,
): () -> Unit {
    val gate = rememberReceiptGate(reference, blocked || reference?.valid() != true)
    SideEffect { if (reference != null) gate.observe(reference, receipt) }
    return remember(gate) { gate::arm }
}

@Composable
internal fun rememberWfV1WriteFeedback(
    expectedOperation: String,
    receipt: ProductWriteReply.Receipt?,
    blocked: Boolean = false,
): () -> Unit {
    val gate = rememberReceiptGate(expectedOperation, blocked || !privateObjectId.matches(expectedOperation))
    SideEffect { gate.observe(expectedOperation, receipt) }
    return remember(gate) { gate::arm }
}

/** Invoke only in the selector's user callback after a real change. */
@Composable
internal fun rememberWfV1SelectionFeedback(): (Boolean) -> Unit {
    val haptics = LocalHapticFeedback.current
    val foreground = rememberWfV1Foreground()
    val epoch = foreground.epoch
    return remember(haptics, epoch) {
        { changed ->
            if (changed && foreground.current(epoch)) {
                WfV1Feedback(haptics::performHapticFeedback).selectionChanged(true)
            }
        }
    }
}
