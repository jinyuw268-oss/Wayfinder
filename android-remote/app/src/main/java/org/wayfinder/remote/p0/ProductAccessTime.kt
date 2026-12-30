package org.wayfinder.remote.p0

import android.os.SystemClock
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import java.time.Instant
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.ui.v1.wfNextRemainingTick

/** Keep the text and the sensitive content on the same tick. A clock change may
 * shorten, but never extend, this display. The owner separately verifies every action. */
internal class ProductAccessTime(private val started: Instant, private val elapsed: Long) {
    private var latest = started

    fun advance(now: Instant, ticks: Long, serverDeadline: Boolean): Instant {
        val progress = started.plusMillis((ticks - elapsed).coerceAtLeast(0))
        latest = maxOf(latest, progress, if (serverDeadline) now else started)
        return latest
    }
}

@Composable
internal fun productAccessNow(deadline: Instant, serverDeadline: Boolean = true): Instant {
    var now by remember(deadline, serverDeadline) { mutableStateOf(Instant.now()) }
    val timer = remember(deadline, serverDeadline) { ProductAccessTime(now, SystemClock.elapsedRealtime()) }
    LaunchedEffect(timer) {
        while (deadline.isAfter(now)) {
            delay(wfNextRemainingTick(deadline, now) ?: break)
            now = timer.advance(Instant.now(), SystemClock.elapsedRealtime(), serverDeadline)
        }
    }
    return now
}
