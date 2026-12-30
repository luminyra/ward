package dev.luminyra.ward

import java.nio.file.Files
import javax.crypto.KeyGenerator
import kotlin.test.*
import kotlinx.coroutines.runBlocking
import org.junit.Assume.assumeTrue

/** sdk/contract/server_test.go starts ward and sets WARD_URL. */
class ServerTest {
    @Test fun signsUpInRefreshesAndOut(): Unit = runBlocking {
        val url = System.getenv("WARD_URL")
        assumeTrue(url != null)
        val appId = System.getenv("WARD_APP_ID")
        val directory = Files.createTempDirectory("ward").toFile()
        val key = KeyGenerator.getInstance("AES").generateKey()
        fun open() = WardSession(url, appId, store = KeystoreSessionStore(directory) { key })
        try {
            val username = "jvm" + System.currentTimeMillis()
            val password = "correct horse battery"
            WardClient(url, appId).register(RegisterRequest(username = username, password = password))
            val session = open()
            val wrong = assertFailsWith<HttpError> { session.login(LoginRequest(username, "wrong password!!")) }
            assertEquals("INVALID_LOGIN", wrong.code)
            val first = session.login(LoginRequest(username, password)).accessToken
            assertEquals(username, session.client.getProfile().username)
            assertNotEquals(first, session.refresh()?.accessToken)

            val restarted = open()
            assertNotNull(restarted.restore())
            assertEquals(username, restarted.client.getProfile().username)
            val copy = Files.createTempDirectory("ward").toFile()
            directory.copyRecursively(copy, overwrite = true)
            restarted.logout()
            assertNull(open().restore())
            // Ward ended the session, not only this device.
            try {
                assertNull(WardSession(url, appId, store = KeystoreSessionStore(copy) { key }).restore())
            } finally {
                copy.deleteRecursively()
            }
        } finally {
            directory.deleteRecursively()
        }
    }
}
