package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.delay

/** The last boundary ends the timer. Keep a sub-second boundary even near the next whole second. */
internal fun wfReviewDelay(now: Instant, boundaries: List<Instant?>): Long? {
    val next = boundaries.filterNotNull().filter { it.isAfter(now) }.minOrNull() ?: return null
    val remaining = Duration.between(now, next)
    return if (remaining.seconds > 0) 1000L else remaining.toMillis().coerceAtLeast(1)
}

@Composable
internal fun wfReviewTime(vararg dates: Instant?): Instant {
    val boundaries = dates.toList()
    val owner = LocalLifecycleOwner.current
    var now by remember(boundaries) { mutableStateOf(Instant.now()) }
    LaunchedEffect(boundaries, owner) {
        if (boundaries.none { it != null && it > now }) return@LaunchedEffect
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            now = maxOf(now, Instant.now())
            var next = wfReviewDelay(now, boundaries)
            while (next != null) {
                delay(next)
                now = maxOf(now, Instant.now())
                next = wfReviewDelay(now, boundaries)
            }
        }
    }
    return now
}
