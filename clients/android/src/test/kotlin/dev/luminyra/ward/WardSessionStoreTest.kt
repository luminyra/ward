package dev.luminyra.ward

import java.io.File
import java.io.IOException
import java.nio.file.Files
import javax.crypto.KeyGenerator
import kotlin.test.*
import kotlinx.coroutines.*
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer

class WardSessionStoreTest {
    private val directory: File = Files.createTempDirectory("ward").toFile()
    private val key = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()
    private val scope = "https://api.test/gateway app"

    @AfterTest fun cleanup() { directory.deleteRecursively() }

    /** Each session accepts its latest token only, and ends when another of its tokens comes back. */
    private class Ward {
        var offline = false
        var status = 0
        val ended = mutableListOf<String>()
        val bodies = mutableListOf<String>()
        var beforeRefresh: () -> Unit = {}
        private var serial = 0
        private val latest = mutableMapOf<String, String>()

        val client = OkHttpClient.Builder().addInterceptor { reply(it.request()) }.build()

        private fun reply(request: Request): Response {
            if (offline) throw IOException("offline")
            val path = request.url.encodedPath.substringAfterLast("/")
            val sent = request.header("Cookie")?.substringAfter("=")
            val user = sent?.substringBefore("-")
            bodies += Buffer().also { request.body?.writeTo(it) }.readUtf8()
            val answer = Response.Builder().request(request).protocol(Protocol.HTTP_1_1).message("test")
            fun answer(code: Int, json: String = "{}") = answer.code(code).body(json.toResponseBody())
            fun tokens(user: String): Response {
                val token = "$user-${++serial}"
                latest[user] = token
                return answer(200, """{"accessToken":"access-$token","accessTokenExpireTime":"2100-01-01T00:00:00Z"}""")
                    .addHeader("Set-Cookie", "__Host-ward_rt_app=$token; Path=/; Max-Age=3600; Secure; HttpOnly").build()
            }
            return when (path) {
                "sessions:login" -> tokens(Regex("\"identifier\":\"(\\w+)\"").find(bodies.last())!!.groupValues[1])
                "sessions:logout" -> { user?.let { ended += it }; answer(200).build() }
                else -> {
                    beforeRefresh()
                    if (status != 0) answer(status).build()
                    else if (user == null || user in ended || latest[user] != sent) answer(401).build()
                    else tokens(user)
                }
            }
        }
    }

    private fun store() = KeystoreSessionStore(directory) { key }
    private fun session(ward: Ward, store: WardSessionStore? = store()) =
        WardSession("https://api.test/gateway", "app", ward.client, store = store)

    private fun stored() = store().load(scope)?.decodeToString()

    @Test fun sessionSurvivesARestart(): Unit = runBlocking {
        val ward = Ward()
        val first = session(ward)
        first.login(LoginRequest("ada"))
        first.refresh("org")
        val second = session(ward)
        assertEquals("access-ada-3", second.restore()?.accessToken)
        assertEquals("""{"organizationId":"org"}""", ward.bodies.last())
        assertEquals("access-ada-3", second.accessToken())
        // The rotated token was stored, so it works once more.
        assertEquals("access-ada-4", session(ward).restore()?.accessToken)
        assertNull(session(ward, null).restore())
    }

    @Test fun storesTheNewTokenBeforeAnyoneGetsTheSession(): Unit = runBlocking {
        val ward = Ward()
        val saved = mutableListOf<String?>()
        val session = WardSession("https://api.test/gateway", "app", ward.client, store = object : WardSessionStore by store() {
            override fun save(scope: String, value: ByteArray) {
                store().save(scope, value)
                saved += Regex("ada-\\d").find(value.decodeToString())?.value
            }
        })
        session.login(LoginRequest("ada"))
        val tokens = List(16) { async(Dispatchers.Default) { session.refresh() } }.awaitAll()
        assertEquals(saved.last(), stored()?.let { Regex("ada-\\d").find(it)?.value })
        for (token in tokens) assertContains(saved, token?.accessToken?.removePrefix("access-"))
        assertNotNull(session(ward).restore())
    }

    @Test fun onlyADefiniteRefusalForgetsTheSession(): Unit = runBlocking {
        val ward = Ward()
        session(ward).login(LoginRequest("ada"))
        for (status in listOf(403, 503)) {
            ward.status = status
            val session = session(ward)
            assertEquals(status, assertFailsWith<HttpError> { session.restore() }.status)
            assertNull(session.accessToken())
        }
        ward.status = 0
        ward.offline = true
        assertFailsWith<IOException> { session(ward).restore() }
        ward.offline = false
        val session = session(ward)
        assertNotNull(session.restore())
        ward.status = 403
        assertFailsWith<HttpError> { session.refresh() }
        assertNotNull(session.accessToken())
        ward.status = 401
        assertFailsWith<HttpError> { session.refresh() }
        assertNull(session.accessToken())
        assertNull(stored())
        assertEquals(emptyList(), directory.list()!!.toList())
    }

    @Test fun aFailedLogoutIsFinishedAfterARestart(): Unit = runBlocking {
        val ward = Ward()
        val first = session(ward)
        first.login(LoginRequest("ada"))
        ward.offline = true
        assertFailsWith<IOException> { first.logout() }
        val second = session(ward)
        assertNull(second.restore())
        assertFalse(second.finishLogout())
        ward.offline = false
        // A newer sign-in stays.
        second.login(LoginRequest("grace"))
        assertTrue(second.finishLogout())
        assertEquals(listOf("ada"), ward.ended)
        assertEquals("access-grace-3", session(ward).restore()?.accessToken)
        assertFalse(stored()!!.contains("ada"))
    }

    @Test fun aFailedLogoutCanBeFinishedWithoutAStore(): Unit = runBlocking {
        val ward = Ward()
        val session = session(ward, null)
        session.login(LoginRequest("ada"))
        ward.offline = true
        assertFailsWith<IOException> { session.logout() }
        ward.offline = false
        assertTrue(session.finishLogout())
        assertEquals(listOf("ada"), ward.ended)
    }

    @Test fun logoutDuringARefreshLeavesNothingBehind(): Unit = runBlocking {
        val ward = Ward()
        val session = session(ward)
        session.login(LoginRequest("ada"))
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        ward.beforeRefresh = { entered.complete(Unit); runBlocking { withTimeout(3000) { release.await() } } }
        val refresh = async(Dispatchers.Default) { session.refresh() }
        withTimeout(3000) { entered.await() }
        val logout = async(Dispatchers.Default) { session.logout() }
        withTimeout(3000) { while (session.accessToken() != null) yield() }
        release.complete(Unit)
        assertNull(refresh.await())
        logout.await()
        assertEquals(listOf("ada"), ward.ended)
        assertNull(stored())
    }

    @Test fun aFailingStoreDoesNotCostTheRunningSession(): Unit = runBlocking {
        val ward = Ward()
        var full = false
        val session = session(ward, object : WardSessionStore by store() {
            override fun save(scope: String, value: ByteArray) {
                if (full) throw IOException("full")
                store().save(scope, value)
            }
        })
        session.login(LoginRequest("ada"))
        full = true
        assertEquals("full", assertFailsWith<IOException> { session.refresh() }.message)
        assertEquals("access-ada-2", session.accessToken())
        session.logout()
        assertNull(session.accessToken())
        assertEquals(listOf("ada"), ward.ended)
    }

    @Test fun keepsScopesApartAndEncrypted() {
        val store = store()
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
