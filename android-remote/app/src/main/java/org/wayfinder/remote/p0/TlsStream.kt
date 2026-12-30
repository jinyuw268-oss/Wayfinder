package org.wayfinder.remote.p0

import java.io.IOException
import java.nio.ByteBuffer
import javax.net.ssl.SSLEngine
import javax.net.ssl.SSLEngineResult.HandshakeStatus
import javax.net.ssl.SSLEngineResult.Status

internal const val MAX_WSS_FRAGMENT = 64 shl 10
private const val TLS_BUFFER = 128 shl 10

internal class TlsPeerClosed : IOException("TLS closed between frames")

/** A blocking TLS byte stream over a length-independent sequence of binary WebSocket fragments. */
internal class TlsStream(
    private val engine: SSLEngine,
    private val next: () -> ByteArray,
    private val emit: (ByteArray) -> Unit
) {
    private val incoming = ByteBuffer.allocate(TLS_BUFFER).apply { flip() }
    private val outgoing = ByteBuffer.allocate(TLS_BUFFER)
    private val plaintext = ByteBuffer.allocate(TLS_BUFFER)
    private var unread = ByteArray(0)
    private var readAt = 0

    fun start() {
        engine.beginHandshake()
        handshakes()
        if (engine.session.protocol != "TLSv1.3") throw IOException("TLS version not approved")
    }

    private fun handshakes() {
        repeat(4096) {
            when (engine.handshakeStatus) {
                HandshakeStatus.NOT_HANDSHAKING, HandshakeStatus.FINISHED -> return
                HandshakeStatus.NEED_TASK -> {
                    val task = engine.delegatedTask ?: throw IOException("missing TLS task")
                    task.run()
                }
                HandshakeStatus.NEED_WRAP -> wrap(ByteBuffer.allocate(0))
                HandshakeStatus.NEED_UNWRAP -> unwrap()
                else -> throw IOException("unexpected TLS handshake state")
            }
        }
        throw IOException("excessive TLS handshake")
    }

    private fun replenish() {
        val b = next()
        if (b.isEmpty() || b.size > MAX_WSS_FRAGMENT || b.size > incoming.capacity() - incoming.remaining()) {
            throw IOException("bad TLS transport fragment")
        }
        incoming.compact()
        incoming.put(b)
        incoming.flip()
    }

    private fun unwrap() {
        repeat(4096) {
            plaintext.clear()
            val r = engine.unwrap(incoming,plaintext)
            when (r.status) {
                Status.BUFFER_UNDERFLOW -> replenish()
                Status.OK -> {
                    if (r.bytesProduced() != 0) {
                        if (unread.size - readAt + r.bytesProduced() > TLS_BUFFER) throw IOException("excessive decrypted queue")
                        val data = ByteArray(r.bytesProduced())
                        plaintext.flip()
                        plaintext.get(data)
                        unread = unread.copyOfRange(readAt,unread.size) + data
                        readAt = 0
                    }
                    if (r.bytesConsumed()==0 && r.bytesProduced()==0 &&
                        r.handshakeStatus==HandshakeStatus.NOT_HANDSHAKING) replenish()
                    else return
                }
                Status.CLOSED -> {
                    if (engine.isInboundDone && r.bytesProduced() == 0) throw TlsPeerClosed()
                    throw IOException("TLS read ended")
                }
                Status.BUFFER_OVERFLOW -> throw IOException("TLS read overflow")
            }
        }
        throw IOException("excessive TLS fragmentation")
    }

    private fun wrap(b: ByteBuffer) {
        outgoing.clear()
        val r = engine.wrap(b,outgoing)
        if (r.status != Status.OK) throw IOException("TLS write ended")
        if (r.bytesProduced() > 0) {
            outgoing.flip()
            while (outgoing.hasRemaining()) {
                val payload = ByteArray(minOf(outgoing.remaining(),MAX_WSS_FRAGMENT))
                outgoing.get(payload)
                emit(payload)
            }
        } else if (r.bytesConsumed() == 0 && engine.handshakeStatus == HandshakeStatus.NOT_HANDSHAKING && b.hasRemaining()) {
            throw IOException("TLS write stalled")
        }
    }

    fun writeFrame(b: ByteArray) {
        if (b.isEmpty() || b.size > MAX_FRAME) throw IOException("bad message size")
        val f = ByteBuffer.allocate(b.size + 4).putInt(b.size).put(b).apply { flip() }
        while (f.hasRemaining()) {
            handshakes()
            wrap(f)
        }
    }

    fun readFrame(): ByteArray {
        val size = ByteBuffer.wrap(read(4, header = true)).int
        if (size !in 1..MAX_FRAME) throw IOException("bad message size")
        return read(size)
    }

    private fun read(n: Int, header: Boolean = false): ByteArray {
        val bytes = ByteArray(n)
        var pos = 0
        while (pos < n) {
            if (readAt == unread.size) {
                try {
                    handshakes()
                    if (readAt == unread.size) unwrap()
                } catch (end: TlsPeerClosed) {
                    if (header && pos == 0) throw end
                    throw IOException("Incomplete TLS frame", end)
                }
            }
            val count = minOf(n - pos, unread.size - readAt)
            unread.copyInto(bytes,pos,readAt,readAt+count)
            pos += count
            readAt += count
        }
        return bytes
    }
}
