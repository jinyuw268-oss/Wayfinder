package org.wayfinder.remote.p0

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import java.time.Instant
import java.util.concurrent.CompletableFuture
import org.wayfinder.remote.p0.ui.v1.WfAction
import org.wayfinder.remote.p0.ui.v1.WfFieldValue
import org.wayfinder.remote.p0.ui.v1.WfPairCode
import org.wayfinder.remote.p0.ui.v1.WfReviewSheet
import org.wayfinder.remote.p0.ui.v1.WfV1Remaining
import org.wayfinder.remote.p0.ui.v1.flow.WfPhoneFingerprint
import org.wayfinder.remote.p0.ui.v1.rememberWfV1Foreground
import org.wayfinder.remote.p0.ui.v1.wfIsolated
import org.wayfinder.remote.p0.ui.v1.wfReviewDismiss
import org.wayfinder.remote.p0.ui.v1.wfTime

/** This confirms an in-person comparison only. Signing still requires a live
 * challenge, current authority and the separate system confirmation. */
internal class InviteApproval(val candidate: InviteCandidate, val until: Instant) {
    val answer = CompletableFuture<Boolean>()

    fun resolve(confirmed: Boolean, current: Boolean, now: Instant) {
        answer.complete(confirmed && current && until.isAfter(now) && inviteConfirmationCode.matches(candidate.code))
    }

    fun cancel() {
        answer.complete(false)
    }
}

@Composable
internal fun ProductInviteReview(prompt: InviteApproval) {
    key(prompt) {
        val foreground = rememberWfV1Foreground()
        val opened = remember { foreground.epoch }
        val now = productAccessNow(prompt.until)
        var closed by remember { mutableStateOf(false) }
        DisposableEffect(prompt) { onDispose { prompt.cancel() } }
        if (closed || prompt.answer.isDone || !foreground.current(opened) || !prompt.until.isAfter(now)) {
            SideEffect { prompt.cancel() }
        } else {
            fun finish(confirmed: Boolean) {
                closed = true
                prompt.resolve(confirmed, foreground.current(opened), Instant.now())
            }
            val candidate = prompt.candidate
            val dismiss: () -> Unit = { finish(false) }
            WfReviewSheet(R.string.wf_access_review, close = dismiss, fullPage = true, immediate = true,
                actions = {
                    WfAction(R.string.wf_access_approve, inviteConfirmationCode.matches(candidate.code)) { finish(true) }
                    WfAction(R.string.wf_v1f_cancel, primary = false, onClick = wfReviewDismiss(dismiss))
                }) {
                Text(stringResource(R.string.wf_access_compare))
                WfFieldValue(R.string.wf_access_new_name, wfIsolated(candidate.alias))
                WfPhoneFingerprint(R.string.wf_v1f_new_device, candidate.id)
                Text(stringResource(R.string.wf_v1f_code))
                WfPairCode(candidate.code)
                ProductViewerScope(candidate.scope)
                WfFieldValue(R.string.wf_access_verify_by, wfTime(prompt.until))
                WfV1Remaining(prompt.until, now = now)
            }
        }
    }
}
