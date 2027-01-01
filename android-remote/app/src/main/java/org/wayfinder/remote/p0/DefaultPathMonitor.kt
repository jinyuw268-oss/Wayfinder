package org.wayfinder.remote.p0

import android.net.ConnectivityManager
import android.net.Network
import android.os.Handler
import android.os.Looper

/** The opaque handle lives only in memory. During browser sign-in it can span
 * a listener restart, so the first notification can be compared with the LAN
 * we actually verified. No network details or identifiers leave the monitor.
 */
internal class DefaultPathChanges(private var current: Long?) {
    val connected get() = current != null

    // activeNetwork can momentarily be null while Android resumes the app.
    // Only a concrete replacement or an explicit onLost invalidates the old path.
    fun resumed(handle: Long?): Boolean = handle != null && available(handle)

    fun available(handle: Long): Boolean {
        if (current == handle) return false
        current = handle
        return true
    }
    fun lost(handle: Long): Boolean {
        if (current != handle) return false
        current = null
        return true
    }
}

internal class DefaultPathMonitor(
    private val connectivity: ConnectivityManager?,
    private val changed: (nowAvailable: Boolean) -> Unit,
) {
    private var active: ConnectivityManager.NetworkCallback? = null
    private var route: DefaultPathChanges? = null

    // An unsupported monitor cannot report a later onAvailable. In that case
    // let the authenticated transport decide, as for a manual refresh.
    val canAttemptRead get() = active == null || route?.connected == true

    // Called only on the main thread. The main Handler also serializes callbacks
    // with Activity stop/start, including events already queued after removal.
    fun start() {
        val manager = connectivity ?: return
        if (active != null) return
        val initial = try {
            manager.activeNetwork?.networkHandle
        } catch (_: RuntimeException) {
            return
        }
        val previous = route
        val state = previous ?: DefaultPathChanges(initial)
        route = state
        if (previous != null && previous.resumed(initial)) changed(true)
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                if (active === this && state.available(network.networkHandle)) changed(true)
            }
            override fun onLost(network: Network) {
                if (active === this && state.lost(network.networkHandle)) changed(false)
            }
        }
        active = callback
        try {
            manager.registerDefaultNetworkCallback(callback, Handler(Looper.getMainLooper()))
        } catch (_: RuntimeException) {
            active = null
        }
    }

    fun stop(keepBrowserPath: Boolean = false) {
        if (!keepBrowserPath) route = null
        val callback = active ?: return
        active = null
        try {
            connectivity?.unregisterNetworkCallback(callback)
        } catch (_: RuntimeException) {
            // The old callback can no longer deliver UI changes even if Android already removed it.
        }
    }
}
