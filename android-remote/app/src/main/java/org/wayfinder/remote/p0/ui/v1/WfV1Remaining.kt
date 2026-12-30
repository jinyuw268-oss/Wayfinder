package org.wayfinder.remote.p0.ui.v1

import android.os.SystemClock
import androidx.annotation.StringRes
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.delay
import org.wayfinder.remote.p0.R
import java.time.Duration
import java.time.Instant

/** Ceiling, including the last fraction of a second. Unknown stays distinct from expired. */
internal fun wfRemainingSeconds(deadline: Instant?, now: Instant): Long? {
    if (deadline == null) return null
    if (!deadline.isAfter(now)) return 0L
    val remaining = Duration.between(now, deadline)
    return remaining.seconds + if (remaining.nano == 0) 0 else 1
}

internal fun wfNextRemainingTick(deadline: Instant?, now: Instant): Long? {
    if (deadline == null || !deadline.isAfter(now)) return null
    val nanos = Duration.between(now, deadline).nano
    return if (nanos == 0) 1_000L else (nanos + 999_999L) / 1_000_000L
}

/** A clock adjustment must not re-open an interval already shown as elapsed. */
internal fun wfRemainingDisplay(previous: Long?, observed: Long?): Long? =
    observed?.let { minOf(it, previous ?: it) }

/** A delayed frame announces the current value once, without replaying skipped milestones. */
internal fun wfRemainingAnnouncement(previous: Long?, seconds: Long?): Boolean {
    if (previous == null) return seconds != null
    if (seconds == null || seconds >= previous) return false
    return previous > 60 && seconds <= 60 || previous > 30 && seconds <= 30 ||
        previous > 10 && seconds <= 10 || seconds == 0L
}

@Composable
private fun remainingClock(deadline: Instant, epoch: Any): Instant {
    var now by remember(deadline, epoch) { mutableStateOf(Instant.now()) }
    LaunchedEffect(deadline, epoch) {
        val started = now
        val elapsed = SystemClock.elapsedRealtime()
        while (deadline.isAfter(now)) {
            val next = wfNextRemainingTick(deadline, now) ?: break
            delay(next)
            val sinceStart = started.plusMillis((SystemClock.elapsedRealtime() - elapsed).coerceAtLeast(0))
            now = maxOf(Instant.now(), sinceStart)
        }
    }
    return now
}

/**
 * Supply an existing display clock when available. Otherwise the local clock
 * runs only in the foreground and only until a real deadline. No state or
 * business action is inferred from this display.
 */
@Composable
internal fun WfV1Remaining(
    deadline: Instant?,
    modifier: Modifier = Modifier,
    now: Instant? = null,
    @StringRes secondsText: Int = R.string.wf_remaining_seconds,
    @StringRes unknownText: Int = R.string.wf_remaining_unknown,
    @StringRes expiredText: Int = R.string.wf_remaining_expired,
) {
    val epoch = rememberWfV1Foreground().epoch ?: return
    val time = now ?: deadline?.let { remainingClock(it, epoch) }
    val observed = time?.let { wfRemainingSeconds(deadline, it) }
    var previous by remember(deadline, epoch) { mutableStateOf<Long?>(null) }
    val seconds = wfRemainingDisplay(previous, observed)
    val announce = remember(seconds, deadline, epoch) { wfRemainingAnnouncement(previous, seconds) }
    SideEffect { previous = seconds }
    val label = when (seconds) {
        null -> stringResource(unknownText)
        0L -> stringResource(expiredText)
        else -> stringResource(secondsText, seconds)
    }
    Text(
        label,
        modifier.semantics { if (announce) liveRegion = LiveRegionMode.Polite },
        style = MaterialTheme.typography.bodyLarge,
    )
}
