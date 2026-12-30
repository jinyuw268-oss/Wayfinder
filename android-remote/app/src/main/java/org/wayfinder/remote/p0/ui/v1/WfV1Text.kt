package org.wayfinder.remote.p0.ui.v1

import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalConfiguration
import java.text.NumberFormat

/** Isolate external names and identifiers inside translated sentences. Only the
 * presentation changes. Embedded direction controls must not end the isolation. */
internal fun wfIsolated(value: String): String = buildString(value.length + 2) {
    append('\u2068')
    for (ch in value) {
        when (ch) {
            '\u061c', '\u200e', '\u200f', in '\u202a'..'\u202e', in '\u2066'..'\u206f' -> append('\ufffd')
            else -> append(ch)
        }
    }
    append('\u2069')
}

@Composable
internal fun wfWholeNumber(value: Number): String =
    NumberFormat.getIntegerInstance(LocalConfiguration.current.locales[0]).format(value)
