package dev.luminyra.ward

import java.io.File
import java.nio.file.Files
import javax.crypto.KeyGenerator
import kotlin.test.*

/** With a key of the JVM in place of the Keystore, which only a device has. */
class KeystoreSessionStoreTest {
    private val directory: File = Files.createTempDirectory("ward").toFile()
    private val key = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()

    @AfterTest fun cleanup() { directory.deleteRecursively() }

    @Test fun keepsScopesApartAndEncrypted() {
        val store = KeystoreSessionStore(directory) { key }
        store.save("a", "secret".encodeToByteArray())
        store.save("b", "other".encodeToByteArray())
        assertEquals("secret", store.load("a")?.decodeToString())
        val files = directory.listFiles()!!
        assertEquals(2, files.size)
        assertTrue(files.none { it.readBytes().decodeToString().contains("secret") })
        // A value moved to another scope, and one sealed by a lost key, do not open.
        files[0].copyTo(files[1], overwrite = true)
        assertEquals(1, listOf("a", "b").count { store.load(it) != null })
        val replaced = KeyGenerator.getInstance("AES").generateKey()
        assertNull(KeystoreSessionStore(directory) { replaced }.load("a"))
        store.delete("a")
        store.delete("a")
        assertNull(store.load("a"))
    }
}
