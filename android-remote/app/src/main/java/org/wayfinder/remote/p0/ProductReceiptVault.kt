package org.wayfinder.remote.p0

import android.app.KeyguardManager
import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.security.KeyStore
import java.time.Instant
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal class ProductReceiptVault<T : ProtectedReceiptHandle> private constructor(
    context: Context, filename: String, private val label: String, private val magic: Int,
    private val parse: (DataInputStream, Instant) -> T?,
) {
    private val file = AtomicFile(File(context.applicationContext.noBackupFilesDir, filename))
    private val packageName = context.applicationContext.packageName
    private val keyguard = context.applicationContext.getSystemService(KeyguardManager::class.java)
    private val limit = 1024

    // Activities share one writer per file, including while the previous screen is being destroyed.
    companion object {
        private var strictFile: ProductReceiptVault<ProductReceiptHandle>? = null
        private var maintenanceFile: ProductReceiptVault<MaintenanceReceiptHandle>? = null

        @Synchronized fun strict(context: Context) = strictFile ?: ProductReceiptVault(context,
            "wayfinder-pending-receipt-v1.bin", "wayfinder.remote.private-receipt.v1", 0x57465231,
            ProductReceiptHandle.Companion::parse).also { strictFile = it }

        @Synchronized fun maintenance(context: Context) = maintenanceFile ?: ProductReceiptVault(context,
            "wayfinder-maintenance-receipt-v1.bin", "wayfinder.remote.maintenance-receipt.v1", 0x57464D31,
            MaintenanceReceiptHandle.Companion::parse).also { maintenanceFile = it }
    }

    fun available() = keyguard
        ?.let { it.isDeviceSecure && !it.isDeviceLocked } == true

    fun hasHandle() = file.baseFile.isFile
    // A handle older than its query lifetime can no longer be read back.
    fun recent() = file.baseFile.isFile &&
        System.currentTimeMillis() - file.baseFile.lastModified() in 0L until 24L * 60 * 60 * 1000

    @Synchronized fun save(keys: DeviceKeys, binding: Binding, handle: T, eligible: () -> Boolean) {
        require(available() && eligible() && handle.live(Instant.now()))
        val metadata = aad(keys, binding)
        val bytes = ByteArrayOutputStream()
        DataOutputStream(bytes).use(handle::encode)
        val raw = bytes.toByteArray()
        try {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE, requireNotNull(accessKey(create = true)))
            cipher.updateAAD(metadata)
            val box = cipher.doFinal(raw)
            val iv = cipher.iv
            try {
                require(iv.size == 12 && box.size in 16..limit)
                val stream = file.startWrite()
                try {
                    DataOutputStream(stream).apply {
                        writeInt(magic)
                        write(iv)
                        writeInt(box.size)
                        write(box)
                        flush()
                    }
                    require(eligible() && available())
                    file.finishWrite(stream)
                } catch (failure: Exception) {
                    file.failWrite(stream)
                    throw failure
                }
            } finally { box.fill(0) }
        } finally { raw.fill(0); metadata.fill(0) }
    }

    @Synchronized fun read(keys: DeviceKeys, binding: Binding, eligible: () -> Boolean): T? =
        open(keys, binding, eligible) { plain ->
            DataInputStream(ByteArrayInputStream(plain)).use { raw -> parse(raw, Instant.now()) }
        }

    // Authenticate the file's binding before deleting it, even when the handle itself has expired.
    @Synchronized fun clearFor(keys: DeviceKeys, binding: Binding) {
        if (open(keys, binding, { true }) { true } == true) clear()
    }

    private fun <R> open(keys: DeviceKeys, binding: Binding, eligible: () -> Boolean, consume: (ByteArray) -> R?): R? {
        if (!available() || !hasHandle() || !eligible()) return null
        return runCatching {
            val existing = accessKey(create = false) ?: return null
            val input = DataInputStream(file.openRead())
            input.use {
                require(it.readInt() == magic)
                val iv = ByteArray(12)
                it.readFully(iv)
                val n = it.readInt()
                require(n in 16..limit)
                val box = ByteArray(n)
                it.readFully(box)
                require(it.read() == -1)
                val metadata = aad(keys, binding)
                try {
                    val cipher = Cipher.getInstance("AES/GCM/NoPadding")
                    cipher.init(Cipher.DECRYPT_MODE, existing, GCMParameterSpec(128, iv))
                    cipher.updateAAD(metadata)
                    val plain = cipher.doFinal(box)
                    try {
                        if (!eligible() || !available()) return null
                        consume(plain)
                    } finally { plain.fill(0) }
                } finally { box.fill(0); metadata.fill(0) }
            }
        }.getOrNull()
    }

    @Synchronized fun clear() {
        file.delete()
        runCatching { store().deleteEntry(label) }
    }

    private fun aad(keys: DeviceKeys, binding: Binding): ByteArray =
        listOf(label, packageName, binding.routerId, binding.origin.toASCIIString(),
            binding.issuer.toASCIIString(), binding.pin, sha256(requireNotNull(keys.existingPublic())).hex())
            .joinToString("\u0000").toByteArray(Charsets.US_ASCII)

    private fun store() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
    private fun accessKey(create: Boolean): SecretKey? {
        val existing = store().getKey(label, null) as? SecretKey
        if (existing != null || !create) return existing
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(label, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setKeySize(256).setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setRandomizedEncryptionRequired(true).setUnlockedDeviceRequired(true).build())
            generateKey()
        }
    }
}
