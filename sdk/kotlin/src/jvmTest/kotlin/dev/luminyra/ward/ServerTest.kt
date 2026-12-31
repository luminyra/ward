package dev.luminyra.ward

import kotlin.test.*
import kotlinx.coroutines.runBlocking
import org.junit.Assume.assumeTrue

/** sdk/contract/server_test.go starts ward and sets WARD_URL. */
class ServerTest {
    @Test fun signsUpInRefreshesAndOut(): Unit = runBlocking {
        val url = System.getenv("WARD_URL")
        assumeTrue(url != null)
        val appId = System.getenv("WARD_APP_ID")
        val store = MemoryStore()
        fun open() = WardSession(url, appId, store = store)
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
        val copy = MemoryStore(store.values.toMutableMap())
        restarted.logout()
        assertNull(open().restore())
        // Ward ended the session, not only this device.
        assertNull(WardSession(url, appId, store = copy).restore())
    }

    @Test fun signsInFromASignedInDevice(): Unit = runBlocking {
        val url = System.getenv("WARD_URL")
        assumeTrue(url != null)
        val appId = System.getenv("WARD_APP_ID")
        fun open() = WardSession(url, appId, store = MemoryStore())
        val username = "dev" + System.currentTimeMillis()
        val password = "correct horse battery"
        val phone = open()
        phone.client.register(RegisterRequest(username = username, password = password))
        phone.login(LoginRequest(username, password))

        val tablet = open()
        val begun = tablet.client.beginDeviceLogin(BeginDeviceLoginRequest("scan", Device(name = "iPad", platform = "ios")))
        val asked = phone.client.claimDeviceLogin(ClaimDeviceLoginRequest(begun.code))
        val number = tablet.client.getDeviceLogin(GetDeviceLoginRequest(begun.secret)).number
        assertTrue(number in asked.numbers.orEmpty())
        phone.client.approveDeviceLogin(ApproveDeviceLoginRequest(begun.code, number))
        tablet.signInWithDevice(SignInWithDeviceRequest(begun.secret))
        assertEquals(username, tablet.client.getProfile().username)
        assertNotNull(tablet.refresh())
        val again = assertFailsWith<HttpError> { tablet.client.signInWithDevice(SignInWithDeviceRequest(begun.secret)) }
        assertEquals("INVALID_DEVICE_LOGIN", again.code)
    }
}
