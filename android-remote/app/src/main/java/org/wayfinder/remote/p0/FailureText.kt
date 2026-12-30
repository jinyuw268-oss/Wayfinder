package org.wayfinder.remote.p0

import android.content.Context

internal fun Context.failureText(cause: Throwable?): String =
    cause.renderFailure { id, args -> getString(id, *args) }
