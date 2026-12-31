package dev.luminyra.ward

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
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

/**
 * Encrypts with a key that never leaves the Android Keystore. Pass a directory that
 * is not backed up, such as `File(context.noBackupFilesDir, "ward")`.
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
        // Replaces the old file atomically.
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

        @Synchronized
        fun keystoreKey(): SecretKey {
            val keys = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
            (keys.getKey(ALIAS, null) as? SecretKey)?.let { return it }
            val spec = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
            return KeyGenerator.getInstance("AES", "AndroidKeyStore").apply { init(spec) }.generateKey()
        }
    }
}
