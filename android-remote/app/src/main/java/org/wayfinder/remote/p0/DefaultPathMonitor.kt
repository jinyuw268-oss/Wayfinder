package org.wayfinder.remote.p0

import android.net.ConnectivityManager
import android.net.Network
import android.os.Handler
import android.os.Looper

/** The opaque system handle is kept only for this foreground listener.
 * No network details, probes, preferences or identifiers leave this class.
 */
internal class DefaultPathChanges(private var current: Long?) {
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
        val state = DefaultPathChanges(initial)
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

    fun stop() {
        val callback = active ?: return
        active = null
        try {
            connectivity?.unregisterNetworkCallback(callback)
        } catch (_: RuntimeException) {
            // The old callback can no longer deliver UI changes even if Android already removed it.
        }
    }
}
