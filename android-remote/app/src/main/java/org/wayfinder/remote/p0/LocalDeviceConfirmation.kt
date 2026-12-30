package org.wayfinder.remote.p0

import android.app.Activity
import android.app.KeyguardManager
import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import androidx.annotation.RequiresApi
import javax.crypto.KeyGenerator
import javax.crypto.Mac
import javax.crypto.SecretKey
import java.security.KeyStore

// Android 10 lacks the required per-use verification and remains read-only.
internal object LocalDeviceConfirmation {
    private const val alias="wayfinder.remote.action-confirm.v1"

    fun available(context:Context):Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return false
        if(context.getSystemService(KeyguardManager::class.java)?.let{it.isDeviceSecure && !it.isDeviceLocked}!=true)return false
        val permitted=BiometricManager.Authenticators.BIOMETRIC_STRONG or BiometricManager.Authenticators.DEVICE_CREDENTIAL
        return context.getSystemService(BiometricManager::class.java)?.canAuthenticate(permitted)==BiometricManager.BIOMETRIC_SUCCESS
    }

    @RequiresApi(Build.VERSION_CODES.R)
    private fun createMac():Mac {
        val store=KeyStore.getInstance("AndroidKeyStore").apply{load(null)}
        val key=(store.getKey(alias,null) as? SecretKey) ?: KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_HMAC_SHA256,"AndroidKeyStore").run{
            init(KeyGenParameterSpec.Builder(alias,KeyProperties.PURPOSE_SIGN)
                .setKeySize(256).setDigests(KeyProperties.DIGEST_SHA256).setUserAuthenticationRequired(true)
                .setUserAuthenticationParameters(0,KeyProperties.AUTH_BIOMETRIC_STRONG or KeyProperties.AUTH_DEVICE_CREDENTIAL)
                .build())
            generateKey()
        }
        return Mac.getInstance("HmacSHA256").apply{init(key)}
    }

    fun prompt(activity:Activity, input:()->ByteArray, signal:CancellationSignal,
        complete:(Boolean)->Unit):Boolean {
        if(Build.VERSION.SDK_INT < Build.VERSION_CODES.R || !available(activity))return false
        return promptOnR(activity,input,signal,false,complete)
    }

    fun promptUnlock(activity: Activity, input: () -> ByteArray, signal: CancellationSignal,
        complete: (Boolean) -> Unit): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R || !available(activity)) return false
        return promptOnR(activity, input, signal, true, complete)
    }

    @RequiresApi(Build.VERSION_CODES.R)
    private fun promptOnR(activity:Activity, input:()->ByteArray, signal:CancellationSignal,
        forUnlock:Boolean, complete:(Boolean)->Unit):Boolean {
        return runCatching {
            val selected=createMac()
            val purpose = if (forUnlock) WfSystemPrompt.UNLOCK else WfSystemPrompt.MAINTENANCE
            val prompt=BiometricPrompt.Builder(activity)
                .setTitle(activity.getString(purpose.title))
                .setSubtitle(activity.getString(purpose.detail))
                .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG or
                    BiometricManager.Authenticators.DEVICE_CREDENTIAL)
                .setConfirmationRequired(true)
                .build()
            fun done(ok:Boolean){if(!signal.isCanceled)complete(ok)}
            prompt.authenticate(BiometricPrompt.CryptoObject(selected),signal,activity.mainExecutor,
                object:BiometricPrompt.AuthenticationCallback(){
                    override fun onAuthenticationError(errorCode:Int,errString:CharSequence){done(false)}
                    override fun onAuthenticationSucceeded(result:BiometricPrompt.AuthenticationResult){
                        if(signal.isCanceled)return
                        val kind=result.authenticationType
                        val proof=if(kind==BiometricPrompt.AUTHENTICATION_RESULT_TYPE_BIOMETRIC ||
                            kind==BiometricPrompt.AUTHENTICATION_RESULT_TYPE_DEVICE_CREDENTIAL)result.cryptoObject?.mac else null
                        if(proof==null || proof!==selected){done(false);return}
                        val bytes=input()
                        val mac=try{runCatching{proof.doFinal(bytes)}.getOrNull()}finally{bytes.fill(0)}
                        val ok=mac?.size==32
                        mac?.fill(0)
                        done(ok)
                    }
                })
            true
        }.getOrDefault(false)
    }
}
