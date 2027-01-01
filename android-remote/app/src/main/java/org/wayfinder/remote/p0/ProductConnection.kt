package org.wayfinder.remote.p0

/**
 * Whether a login keeps the connection at once. A login to another router replaces the saved one
 * only after that router accepts this phone.
 */
internal fun keepAfterLogin(saved: Binding?, login: Binding, hasSaved: Boolean): Boolean =
    if (hasSaved) saved == login else saved == null

/** Whether a start goes on to the saved connection by itself. Signing out stops that until the next sign-in. */
internal fun reopenSaved(hasSaved: Boolean, hasSession: Boolean, loginPending: Boolean, signedOut: Boolean,
    locked: Boolean, tried: Boolean): Boolean =
    hasSaved && !hasSession && !loginPending && !signedOut && !locked && !tried
