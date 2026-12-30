package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import org.wayfinder.remote.p0.P3Outcome
import org.wayfinder.remote.p0.P3Reference
import org.wayfinder.remote.p0.ProductWriteReply
import java.util.concurrent.atomic.AtomicBoolean

/**
 * One instance per explicit user action. A pending reply never consumes the final signal.
 * The gate retains neither the operation identifier nor the response.
 */
internal class WfV1Feedback(private val emit: (HapticFeedbackType) -> Unit) {
    private val available = AtomicBoolean(true)

    private fun once(type: HapticFeedbackType) {
        if (!available.compareAndSet(true, false)) return
        try {
            emit(type)
        } catch (_: UnsupportedOperationException) {
            // A platform without this effect still displays the receipt.
        } catch (_: SecurityException) {
            // Respect disabled platform feedback. Do not retry or change the action.
        }
    }

    fun retire() {
        available.set(false)
    }

    fun selectionChanged(changed: Boolean) {
        if (changed) once(HapticFeedbackType.SegmentTick)
    }

    fun warning() = once(HapticFeedbackType.Reject)

    fun receipt(reference: P3Reference, reply: P3Outcome?) {
        if (reply == null || !reference.valid() || reply.id != reference.id || reply.confirmBy != null) return
        finalPhase(reply.phase)
    }

    fun receipt(expectedOperation: String, reply: ProductWriteReply.Receipt?) {
        if (reply == null || expectedOperation.isBlank() || reply.operationId != expectedOperation ||
            reply.confirmBy != null
        ) return
        finalPhase(reply.phase)
    }

    private fun finalPhase(phase: String) {
        when (phase) {
            "confirmed" -> once(HapticFeedbackType.Confirm)
            "rolledBack", "conflict", "needsLocal" -> warning()
        }
    }
}

/** Use platform feedback so the system haptic setting remains in control. */
@Composable
internal fun rememberWfV1Feedback(generation: Long, enabled: Boolean = true): WfV1Feedback {
    val haptics = LocalHapticFeedback.current
    val gate = remember(generation, enabled, haptics) {
        WfV1Feedback(haptics::performHapticFeedback).also { if (!enabled) it.retire() }
    }
    DisposableEffect(gate) { onDispose { gate.retire() } }
    return gate
}
