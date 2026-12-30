package dev.luminyra.ward

import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.KeyStore
import java.security.MessageDigest
import javax.crypto.AEADBadTagException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import kotlinx.serialization.Serializable

/**
 * Keeps one small secret value per scope across process restarts. The value lets its
 * holder act as the user, so an implementation must encrypt it and keep it out of
 * backups. A scope names one app at one ward. Use one [WardSession] per store and scope.
 */
interface WardSessionStore {
    /** Null if there is none, or if it cannot be decrypted any more. */
    fun load(scope: String): ByteArray?
    /** Replaces the value as a whole. It must be durable on return. */
    fun save(scope: String, value: ByteArray)
    fun delete(scope: String)
}

/** A refresh token and the end of its life in Unix milliseconds. */
@Serializable
internal class RefreshCredential(val token: String, val expiresAt: Long) {
    val usable get() = token.isNotEmpty() && expiresAt > System.currentTimeMillis()
    override fun toString() = "RefreshCredential([redacted])"
}

/** What a [WardSessionStore] holds. Signed-out sessions are only ever used to finish their sign-out. */
@Serializable
internal class StoredSessions(
    val scope: String,
    val current: RefreshCredential? = null,
    val organizationId: String? = null,
    val signedOut: List<RefreshCredential> = emptyList(),
) {
    override fun toString() = "StoredSessions([redacted])"
}

/**
 * Encrypts with a key that never leaves the Android Keystore. Pass a directory that
 * is not backed up, such as `File(context.noBackupFilesDir, "ward")`. Android only.
 */
class KeystoreSessionStore internal constructor(
    private val directory: File,
    private val key: () -> SecretKey,
) : WardSessionStore {
    constructor(directory: File) : this(directory, ::keystoreKey)

    private fun file(scope: String): File {
        val name = MessageDigest.getInstance("SHA-256").digest(scope.encodeToByteArray())
            .joinToString("") { "%02x".format(it) }
        return File(directory, name)
    }

    @Synchronized
    override fun load(scope: String): ByteArray? {
        val sealed = file(scope).takeIf { it.exists() }?.readBytes() ?: return null
        if (sealed.size <= IV) return null
        return try {
            cipher(Cipher.DECRYPT_MODE, scope, GCMParameterSpec(128, sealed, 0, IV)).doFinal(sealed, IV, sealed.size - IV)
        } catch (_: AEADBadTagException) {
            null // Sealed by a key that is gone, for example before a device transfer.
        }
    }

    @Synchronized
    override fun save(scope: String, value: ByteArray) {
        directory.mkdirs()
        val target = file(scope)
        val next = File(directory, target.name + ".new")
        val cipher = cipher(Cipher.ENCRYPT_MODE, scope, null)
        FileOutputStream(next).use {
            it.write(cipher.iv + cipher.doFinal(value))
            it.fd.sync()
        }
        // An atomic replacement on Android. java.nio.file would need API 26.
        if (!next.renameTo(target)) throw IOException("Cannot store the session")
    }

    @Synchronized
    override fun delete(scope: String) {
        val file = file(scope)
        if (!file.delete() && file.exists()) throw IOException("Cannot delete the session")
    }

    // The Keystore picks the nonce itself and refuses one from outside.
    private fun cipher(mode: Int, scope: String, nonce: GCMParameterSpec?) = Cipher.getInstance("AES/GCM/NoPadding").apply {
        if (nonce == null) init(mode, key()) else init(mode, key(), nonce)
        updateAAD(scope.encodeToByteArray())
    }

    private companion object {
        const val IV = 12
        const val ALIAS = "dev.luminyra.ward.session"

        // This library is plain JVM code, without the Android SDK to compile against.
        @Synchronized
        fun keystoreKey(): SecretKey {
            val keys = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
            (keys.getKey(ALIAS, null) as? SecretKey)?.let { return it }
            val type = Class.forName("android.security.keystore.KeyGenParameterSpec\$Builder")
            val builder = type.getConstructor(String::class.java, Int::class.javaPrimitiveType)
                .newInstance(ALIAS, 3) // PURPOSE_ENCRYPT or PURPOSE_DECRYPT
            type.getMethod("setBlockModes", Array<String>::class.java).invoke(builder, arrayOf("GCM"))
            type.getMethod("setEncryptionPaddings", Array<String>::class.java).invoke(builder, arrayOf("NoPadding"))
            type.getMethod("setKeySize", Int::class.javaPrimitiveType).invoke(builder, 256)
            val spec = type.getMethod("build").invoke(builder) as java.security.spec.AlgorithmParameterSpec
            return KeyGenerator.getInstance("AES", "AndroidKeyStore").apply { init(spec) }.generateKey()
        }
    }
}
