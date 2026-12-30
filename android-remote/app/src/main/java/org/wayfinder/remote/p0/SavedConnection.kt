package org.wayfinder.remote.p0

/** Every Activity opens the same file. Only local storage work takes this lock. */
internal object SavedConnectionFile {
    @Synchronized fun <T> access(action: () -> T): T = action()
}

/** The process keeps one generation of consent, shared by all Activities. */
internal class SavedConnections {
    @Volatile private var generation = Any()

    // Capture the generation before queuing an interactive login or opening a saved connection.
    fun begin(restored: Boolean = false) = Session(generation, restored)

    fun delete(clear: () -> Unit) {
        generation = Any()
        clear()
    }

    inner class Session internal constructor(@Volatile private var owner: Any, @Volatile private var attached: Boolean) {
        @Volatile private var pending: Save? = null
        val saved get() = attached && owner === generation

        // Reserve before scheduling, even for the first automatic save. This monitor never guards network I/O.
        @Synchronized fun request(manual: Boolean = false): Save? {
            val issued = generation
            if (!manual && (owner !== issued || attached || pending != null)) return null
            return Save(issued).also { pending = it }
        }

        inner class Save internal constructor(private val issued: Any) {
            fun write(current: () -> Boolean, store: (wanted: () -> Boolean) -> Unit): Boolean {
                val wanted = { pending === this && issued === generation && current() }
                var success = false
                try {
                    if (!wanted()) return false
                    store(wanted)
                    success = wanted()
                    return success
                } finally {
                    synchronized(this@Session) {
                        if (pending === this) {
                            pending = null
                            if (success && issued === generation) {
                                owner = issued
                                attached = true
                            }
                        }
                    }
                }
            }
        }

        fun writeBack(current: () -> Boolean, store: (wanted: () -> Boolean) -> Unit) {
            val issued = owner
            val wanted = { attached && owner === issued && issued === generation && current() }
            if (wanted()) store(wanted)
        }
    }
}
