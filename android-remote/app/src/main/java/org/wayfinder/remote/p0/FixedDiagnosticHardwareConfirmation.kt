package org.wayfinder.remote.p0

import android.app.Activity
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyInfo
import android.security.keystore.KeyProperties
import androidx.annotation.RequiresApi
import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import java.util.concurrent.atomic.AtomicBoolean

/** No software signing, no HMAC fallback, no authentication reuse window. */
internal object FixedDiagnosticHardwareConfirmation {
    private const val alias = "wayfinder.remote.fixed-diagnostic.confirmation.v1"

    /** A candidate is not permission to measure. An independent owner verifier must validate the
     * chain, fresh enrollment challenge and per-operation hardware policy before returning an
     * authenticated grant matching this exact SPKI. No chain is sent or persisted here. */
    internal data class Candidate(val spki: String, val chain: List<ByteArray>)

    fun prepareEnrollment(issuedChallenge: ByteArray): Candidate? {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R ||
            issuedChallenge.size != 32 || issuedChallenge.all { it == 0.toByte() }) return null
        return enrollOnR(issuedChallenge)
    }

    @RequiresApi(Build.VERSION_CODES.R)
    @Suppress("DEPRECATION")
    private fun inspect(store: KeyStore): PrivateKey? {
        val privateKey = store.getKey(alias, null) as? PrivateKey ?: return null
        val info = KeyFactory.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore")
            .getKeySpec(privateKey, KeyInfo::class.java)
        if (!info.isInsideSecureHardware || !info.isUserAuthenticationRequired ||
            !info.isUserAuthenticationRequirementEnforcedBySecureHardware ||
            info.userAuthenticationValidityDurationSeconds !in -1..0 ||
            info.userAuthenticationType != KeyProperties.AUTH_BIOMETRIC_STRONG) return null
        return privateKey
    }

    @RequiresApi(Build.VERSION_CODES.R)
    private fun enrollOnR(challenge: ByteArray): Candidate? = runCatching {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        if (store.containsAlias(alias)) return null // no automatic replacement or enrollment replay
        KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore").run {
            initialize(KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256)
                .setUserAuthenticationRequired(true)
                .setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG)
                .setInvalidatedByBiometricEnrollment(true)
                .setAttestationChallenge(challenge.copyOf()).build())
            generateKeyPair()
        }
        inspect(store) ?: return null
        val chain = store.getCertificateChain(alias) ?: return null
        if (chain.size !in 2..8) return null
        Candidate(presenceB64(chain[0].publicKey.encoded), chain.map { it.encoded.copyOf() })
    }.getOrNull()

    fun sign(activity: Activity, binding: DiagnosticPresenceBinding, signal: CancellationSignal,
             exactInput: () -> ByteArray?, complete: (String?) -> Unit): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R ||
            !binding.usable() || signal.isCanceled) return false
        return signOnR(activity, binding.enrolledSpki, signal, exactInput, complete)
    }

    @RequiresApi(Build.VERSION_CODES.R)
    private fun signOnR(activity: Activity, spki: String, signal: CancellationSignal,
         exactInput: () -> ByteArray?, complete: (String?) -> Unit): Boolean = runCatching {
        val stores = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        if (presenceB64(stores.getCertificate(alias)?.publicKey?.encoded ?: return false) != spki)
            return false
        val privateKey = inspect(stores) ?: return false
        val signer = Signature.getInstance("SHA256withECDSA").apply { initSign(privateKey) }
        val completed = AtomicBoolean()
        fun done(value: String?) {
            if (completed.compareAndSet(false,true) && !signal.isCanceled) complete(value)
        }
        val purpose = WfSystemPrompt.FIXED_DIAGNOSTIC
        val prompt = BiometricPrompt.Builder(activity)
            .setTitle(activity.getString(purpose.title))
            .setSubtitle(activity.getString(purpose.detail))
            .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
            .setNegativeButton(activity.getString(R.string.wf_v1f_cancel), activity.mainExecutor) { _, _ -> done(null) }
            .setConfirmationRequired(true).build()
        prompt.authenticate(BiometricPrompt.CryptoObject(signer),signal,activity.mainExecutor,
            object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationError(code: Int, text: CharSequence) = done(null)
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    if (signal.isCanceled || result.authenticationType != BiometricPrompt.AUTHENTICATION_RESULT_TYPE_BIOMETRIC ||
                        result.cryptoObject?.signature !== signer) { done(null); return }
                    val data = runCatching(exactInput).getOrNull() ?: run { done(null); return }
                    val proof = try {
                        runCatching { signer.update(data); presenceB64(signer.sign()) }.getOrNull()
                    } finally { data.fill(0) }
                    done(proof)
                }
            })
        true
    }.getOrDefault(false)
}
