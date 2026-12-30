package org.wayfinder.remote.p0

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.Signature
import java.security.spec.ECGenParameterSpec

internal class DeviceKeys {
    private val alias = "wayfinder.remote.p0.device"
    private fun keyStore() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    fun existingPublic():ByteArray? = keyStore().getCertificate(alias)?.publicKey?.encoded

    /** Unbinding only. The router then treats this phone as a new one that needs approval. */
    fun delete() = keyStore().deleteEntry(alias)

    fun publicKey(): ByteArray {
        val store = keyStore()
        if (!store.containsAlias(alias)) {
            KeyPairGenerator.getInstance("EC", "AndroidKeyStore").apply {
                initialize(
                    KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
                        .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
                        .setDigests(KeyProperties.DIGEST_SHA256)
                        .build()
                )
            }.generateKeyPair()
        }
        return requireNotNull(keyStore().getCertificate(alias)).publicKey.encoded
    }

    fun sign(input: ByteArray): ByteArray {
        val key = (keyStore().getEntry(alias, null) as KeyStore.PrivateKeyEntry).privateKey
        return Signature.getInstance("SHA256withECDSA").apply {
            initSign(key)
            update(input)
        }.sign()
    }
}
