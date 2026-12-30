package org.wayfinder.remote.p0

import androidx.annotation.StringRes

internal enum class P0ReadPhase(@get:StringRes val labelRes: Int) {
    NO_SESSION(R.string.wf_diagnostic_sign_in),
    READY(R.string.wf_diagnostic_connect),
    READING(R.string.wf_diagnostic_reading),
    READ_COMPLETE(R.string.wf_diagnostic_read_complete),
    INTERRUPTED(R.string.wf_diagnostic_interrupted),
    RECHECK(R.string.wf_diagnostic_recheck),
    READ_AGAIN(R.string.wf_diagnostic_again),
    CONFIG_CHANGED(R.string.wf_diagnostic_changed)
}

internal data class P0StatusPanel(
    val connection: P0ReadPhase = P0ReadPhase.NO_SESSION,
) {
    companion object {
        fun ready() = P0StatusPanel(P0ReadPhase.READY)
    }
}
