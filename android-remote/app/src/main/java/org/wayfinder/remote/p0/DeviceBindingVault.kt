package org.wayfinder.remote.p0

import android.app.KeyguardManager
import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.net.URI
import java.security.KeyStore
import java.time.Instant
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import org.json.JSONObject

private const val bindingMagic=0x57464231
private const val maxBindingBox=24*1024
private const val bindingKeyAlias="wayfinder.remote.local-connection.v1"

internal class SavedRemoteBinding(
    val binding:Binding,val metadata:Metadata,val client:String,val refresh:String,val savedAt:Instant,
) {
    override fun toString()="[encrypted local remote binding]"
}

// Optional local profile. No Access bearer, passwords, device private key,
// invitations, recovery material, operation queue, or cached view is saved.
internal class DeviceBindingVault(context:Context){
    private val app=context.applicationContext
    private val boxFile=AtomicFile(File(app.noBackupFilesDir,"wayfinder-bound-v1.bin"))
    private val label="Wayfinder signed local binding v1\u0000"+app.packageName+"\u0000"

    // A Keystore wrapping key is not a substitute for an actual Android lock.
    // Android 12–14 may also reject unlocked-device-required keys without one.
    fun isReady():Boolean=
        app.getSystemService(KeyguardManager::class.java)?.let{it.isDeviceSecure && !it.isDeviceLocked}==true

    fun hasSaved():Boolean = SavedConnectionFile.access { boxFile.baseFile.isFile }

    fun save(keys:DeviceKeys,b:SavedRemoteBinding,current:()->Boolean={true}) = SavedConnectionFile.access {
        require(isReady() && sane(b,Instant.now()) && current())
        val pub=requireNotNull(keys.existingPublic())
        val data=JSONObject().put("origin",b.binding.origin.toASCIIString()).put("issuer",b.binding.issuer.toASCIIString())
            .put("router",b.binding.routerId).put("pin",b.binding.pin).put("authorization",b.metadata.authorization.toASCIIString())
            .put("tokenEndpoint",b.metadata.token.toASCIIString()).put("resource",b.metadata.resource.toASCIIString())
            .put("client",b.client).put("refresh",b.refresh).put("savedAt",b.savedAt.toString())
            .toString().toByteArray(Charsets.UTF_8)
        try{
            val cipher=Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE,requireNotNull(accessKey(true)))
            cipher.updateAAD(aad(pub))
            val iv=cipher.iv
            val encrypted=cipher.doFinal(data)
            require(iv.size==12 && encrypted.size in 16..maxBindingBox)
            val stream=boxFile.startWrite()
            try{
                DataOutputStream(stream).apply {
                    writeInt(bindingMagic);write(iv);writeInt(encrypted.size);write(encrypted);flush()
                }
                require(isReady() && current())
                boxFile.finishWrite(stream)
            }catch(e:Exception){boxFile.failWrite(stream);throw e}
            finally{encrypted.fill(0)}
        }finally{data.fill(0)}
    }

    // Reading keeps the box: an outage during refresh must not lose the connection. A verified
    // successor overwrites it.
    fun read(keys:DeviceKeys):SavedRemoteBinding? = SavedConnectionFile.access { readLocked(keys) }

    // A locked or expired saved profile is still present. Its owner is unknown until it can be opened.
    fun keepLogin(keys: DeviceKeys, login: Binding): Boolean = SavedConnectionFile.access {
        keepAfterLogin(readLocked(keys)?.binding, login, hasSaved())
    }

    private fun readLocked(keys:DeviceKeys):SavedRemoteBinding?{
        if(!isReady() || !hasSaved())return null
        try{
            val pub=keys.existingPublic() ?: return null
            val existing=accessKey(false) ?: return null
            val opened=DataInputStream(boxFile.openRead()).use{input->
                val nonce=ByteArray(12)
                require(input.readInt()==bindingMagic)
                input.readFully(nonce)
                val n=input.readInt()
                require(n in 16..maxBindingBox)
                val encrypted=ByteArray(n)
                input.readFully(encrypted)
                require(input.read()==-1)
                try{
                    val cipher=Cipher.getInstance("AES/GCM/NoPadding")
                    cipher.init(Cipher.DECRYPT_MODE,existing,GCMParameterSpec(128,nonce))
                    cipher.updateAAD(aad(pub))
                    cipher.doFinal(encrypted)
                }finally{encrypted.fill(0)}
            }
            return try{parse(opened.toString(Charsets.UTF_8))}finally{opened.fill(0)}
        }catch(_:Exception){return null}
    }

    fun clear() = SavedConnectionFile.access {
        boxFile.delete()
        runCatching{keyStore().deleteEntry(bindingKeyAlias)}
        Unit
    }

    private fun parse(raw:String):SavedRemoteBinding?{
        val json=JSONObject(raw)
        require(json.keys().asSequence().toSet()==setOf("origin","issuer","router","pin","authorization",
            "tokenEndpoint","resource","client","refresh","savedAt"))
        fun field(key:String)=json.opt(key) as? String ?: error("invalid encrypted binding")
        val bound=Binding(URI(field("origin")),URI(field("issuer")),field("router"),field("pin"))
        val m=Metadata(bound.approved(URI(field("authorization"))),bound.approved(URI(field("tokenEndpoint"))),
            null,bound.oauthResource(URI(field("resource"))))
        return SavedRemoteBinding(bound,m,field("client"),field("refresh"),Instant.parse(field("savedAt")))
            .takeIf {sane(it,Instant.now())}
    }

    private fun sane(v:SavedRemoteBinding,now:Instant):Boolean {
        return v.client.length in 1..256 && v.client.all{it.code in 33..126} &&
            v.refresh.length in 1..8192 && v.refresh.all{it.code in 33..126} &&
            v.metadata.authorization.rawQuery==null &&
            runCatching { v.binding.approved(v.metadata.authorization);v.binding.approved(v.metadata.token);v.binding.oauthResource(v.metadata.resource) }.isSuccess &&
            !v.savedAt.isAfter(now.plusSeconds(30)) && !v.savedAt.isBefore(now.minusSeconds(30L*24*60*60))
    }

    private fun aad(pub:ByteArray)=(label+sha256(pub).hex()).toByteArray(Charsets.US_ASCII)
    private fun keyStore()=KeyStore.getInstance("AndroidKeyStore").apply{load(null)}
    private fun accessKey(create:Boolean):SecretKey?{
        val exists=keyStore().getKey(bindingKeyAlias,null) as? SecretKey
        if(exists!=null || !create)return exists
        val fromStore=KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES,"AndroidKeyStore")
        fromStore.init(KeyGenParameterSpec.Builder(bindingKeyAlias,KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setKeySize(256).setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setRandomizedEncryptionRequired(true).setUnlockedDeviceRequired(true).build())
        return fromStore.generateKey()
    }
}
