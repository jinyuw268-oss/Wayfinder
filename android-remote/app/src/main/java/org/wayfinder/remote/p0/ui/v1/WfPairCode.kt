package org.wayfinder.remote.p0.ui.v1

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextDirection
import org.wayfinder.remote.p0.R
import org.wayfinder.remote.p0.inviteConfirmationCode

internal fun wfPairCodeText(code: String, spoken: Boolean): String? {
    if (!inviteConfirmationCode.matches(code)) return null
    return code.chunked(if (spoken) 1 else 3).joinToString(" ")
}

/** Match both phones, including leading zeroes. Never auto-copy or read the invitation. */
@Composable
internal fun WfPairCode(code: String) {
    val display = wfPairCodeText(code, spoken = false)
    if (display == null) {
        Text(stringResource(R.string.wf_access_bad_code))
        return
    }
    val speak = stringResource(R.string.wf_v1f_spoken_code, wfPairCodeText(code, spoken = true).orEmpty())
    Text(
        display, Modifier.clearAndSetSemantics { contentDescription = speak },
        fontFamily = FontFamily.Monospace,
        style = MaterialTheme.typography.headlineMedium.copy(textDirection = TextDirection.Ltr),
    )
}
