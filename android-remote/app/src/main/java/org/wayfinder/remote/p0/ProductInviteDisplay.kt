package org.wayfinder.remote.p0

import android.os.SystemClock
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextDirection
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import java.time.Instant

/** The owner removes this subtree on pause, expiry, concealment or submission.
 * Only non-secret instructions enter accessibility semantics. */
@Composable
internal fun ProductInviteDisplay(binding: Binding, receipt: InviteReceipt) {
    val code = receipt.reveal(Instant.now(), SystemClock.elapsedRealtime()) ?: return
    val grid = remember(binding, receipt) {
        runCatching {
            QRCodeWriter().encode(invitePairingText(binding, code, receipt.expiresAt, Instant.now()),
                BarcodeFormat.QR_CODE, 1, 1, mapOf(EncodeHintType.CHARACTER_SET to "UTF-8"))
        }.getOrNull()
    }
    DisposableEffect(grid) { onDispose { grid?.clear() } }
    val qr = stringResource(R.string.wf_access_qr)
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        if (grid == null || constraints.maxWidth < grid.width) {
            Text(stringResource(R.string.wf_access_no_qr))
        } else {
            Canvas(Modifier.fillMaxWidth().aspectRatio(1f).clearAndSetSemantics { contentDescription = qr }) {
                // QR modules require an opaque white quiet zone, including in dark mode.
                drawRect(Color.White)
                val step = (size.minDimension / grid.width).toInt().toFloat()
                val inset = ((size.minDimension - step * grid.width) / 2).toInt().toFloat()
                for (x in 0 until grid.width) for (y in 0 until grid.height) {
                    if (grid[x, y]) drawRect(Color.Black, Offset(inset + step * x, inset + step * y), Size(step, step))
                }
            }
        }
    }
    val description = stringResource(R.string.wf_access_shown)
    Text(
        code.chunked(11).joinToString("\n"), Modifier.clearAndSetSemantics { contentDescription = description },
        fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyLarge.copy(textDirection = TextDirection.Ltr),
    )
}
