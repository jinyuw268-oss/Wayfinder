package org.wayfinder.remote.p0

/** Local-only correlation. No session object, destination URI or device identity is retained. */
internal class DiagnosticExportTicket

/** Only current local lifecycle values; no identity or session object is retained. */
internal data class DiagnosticSessionSignal(val epoch: Long, val hasSession: Boolean)

internal enum class DiagnosticExportNotice {
    NONE, REPREVIEW, CLOSED, CANCELED, CHOOSER_FAILED, SAVED, WRITE_FAILED
}

internal data class DiagnosticExportDisplay(
    val payload: String?,
    val notice: DiagnosticExportNotice,
    val previousWrite: DiagnosticExportNotice?,
    val waiting: Boolean,
    val canSave: Boolean
)

/**
 * The preview, the system selection, and the writer are separate lifetimes.
 * All transitions are synchronized because the writer claims its work from
 * the existing background executor. The only session signal is the existing
 * pair of local generation and whether a session is present; foreground
 * presentation changes alone do not invalidate it.
 */
internal class DiagnosticExportState {
    private class Preview(val payload: String, val identity: Any = Any())
    private class Selection(val ticket: DiagnosticExportTicket, val previewIdentity: Any)
    private class Queued(val selection: Selection, val payload: String)

    private var preview: Preview? = null
    private var pending: Selection? = null
    private var queued: Queued? = null
    private var writing: Selection? = null
    private var sessionSignal: DiagnosticSessionSignal? = null
    private var notice = DiagnosticExportNotice.NONE
    private var previousWrite: DiagnosticExportNotice? = null

    @Synchronized
    fun display(): DiagnosticExportDisplay {
        val waiting = pending != null || queued != null || writing != null
        return DiagnosticExportDisplay(preview?.payload, notice, previousWrite, waiting, preview != null && !waiting)
    }

    @Synchronized
    fun observeSession(signal: DiagnosticSessionSignal) = observeLocked(signal)

    private fun observeLocked(signal: DiagnosticSessionSignal) {
        val previous = sessionSignal
        if (previous != null && previous != signal) invalidateLocked(DiagnosticExportNotice.REPREVIEW)
        sessionSignal = signal
    }

    @Synchronized
    fun showPreview(payload: String, signal: DiagnosticSessionSignal) {
        observeLocked(signal)
        // A new explicit preview replaces any not-yet-started write, while an
        // outstanding chooser ticket is retained only to reject its old result.
        queued = null
        preview = Preview(payload)
        notice = DiagnosticExportNotice.NONE
        if (writing == null) previousWrite = null
    }

    @Synchronized
    fun invalidate() = invalidateLocked(DiagnosticExportNotice.REPREVIEW)

    @Synchronized
    fun closePreview() = invalidateLocked(DiagnosticExportNotice.CLOSED)

    private fun invalidateLocked(reason: DiagnosticExportNotice) {
        if (preview != null || pending != null || queued != null || writing != null) notice = reason
        preview = null
        queued = null
        // pending retains only an opaque local ticket + preview identity.
        // An already claimed writer is not canceled or misreported.
    }

    @Synchronized
    fun requestSelection(signal: DiagnosticSessionSignal): DiagnosticExportTicket? {
        observeLocked(signal)
        val selected = preview ?: return null
        if (pending != null || queued != null || writing != null) return null
        val ticket = DiagnosticExportTicket()
        pending = Selection(ticket, selected.identity)
        notice = DiagnosticExportNotice.NONE
        previousWrite = null
        return ticket
    }

    @Synchronized
    fun chooserFailed(ticket: DiagnosticExportTicket) {
        val selection = pending ?: return
        if (selection.ticket !== ticket) return
        pending = null
        if (preview?.identity === selection.previewIdentity) notice = DiagnosticExportNotice.CHOOSER_FAILED
    }

    @Synchronized
    fun selectionResult(ticket: DiagnosticExportTicket, usableDestination: Boolean, signal: DiagnosticSessionSignal): Boolean {
        observeLocked(signal)
        val selection = pending ?: return false
        if (selection.ticket !== ticket) return false
        pending = null
        val current = preview
        if (current == null || current.identity !== selection.previewIdentity) return false
        if (!usableDestination) {
            notice = DiagnosticExportNotice.CANCELED
            return false
        }
        queued = Queued(selection, current.payload)
        return true
    }

    /**
     * Called immediately before the existing writer opens the output stream.
     * Until this atomic claim, close or invalidation removes the queued bytes.
     * After the claim, only the actual result of this operation is reported.
     */
    @Synchronized
    fun beginWrite(ticket: DiagnosticExportTicket, signal: DiagnosticSessionSignal): String? {
        observeLocked(signal)
        val job = queued ?: return null
        if (job.selection.ticket !== ticket || writing != null) return null
        if (preview?.identity !== job.selection.previewIdentity) {
            queued = null
            return null
        }
        queued = null
        writing = job.selection
        return job.payload
    }

    @Synchronized
    fun scheduleFailed(ticket: DiagnosticExportTicket) {
        val job = queued ?: return
        if (job.selection.ticket !== ticket) return
        queued = null
        if (preview?.identity === job.selection.previewIdentity) notice = DiagnosticExportNotice.WRITE_FAILED
    }

    @Synchronized
    fun finishWrite(ticket: DiagnosticExportTicket, succeeded: Boolean) {
        val operation = writing ?: return
        if (operation.ticket !== ticket) return
        writing = null
        val result = if (succeeded) DiagnosticExportNotice.SAVED else DiagnosticExportNotice.WRITE_FAILED
        if (preview?.identity === operation.previewIdentity) notice = result
        else previousWrite = result
    }
}
