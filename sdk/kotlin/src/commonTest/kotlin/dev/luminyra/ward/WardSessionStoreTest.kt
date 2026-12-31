package dev.luminyra.ward

import kotlin.test.*
import kotlinx.coroutines.*
import kotlinx.io.IOException

class WardSessionStoreTest {
    private val store = MemoryStore()
    private val scope = "https://api.test/gateway app"

    /** Each session accepts its latest token only, and ends when another of its tokens comes back. */
    private class Ward {
        var offline = false
        var status = 0
        val ended = mutableListOf<String>()
        val bodies = mutableListOf<String>()
        var beforeRefresh: suspend () -> Unit = {}
        /** The old token is spent, and the answer still on its way. */
        var afterRefresh: suspend () -> Unit = {}
        private var serial = 0
        private val latest = mutableMapOf<String, String>()

        val client = mock { reply(it) }

        private suspend fun reply(request: Sent): Reply {
            if (offline) throw IOException("offline")
            val path = request.url.encodedPath.substringAfterLast("/")
            val sent = request.headers["Cookie"]?.substringAfter("=")
            val user = sent?.substringBefore("-")
            bodies += request.body
            fun tokens(user: String): Reply {
                val token = "$user-${++serial}"
                latest[user] = token
                return Reply("""{"accessToken":"access-$token","accessTokenExpireTime":"2100-01-01T00:00:00Z"}""",
                    headers = arrayOf("Set-Cookie" to "__Host-ward_rt_app=$token; Path=/; Max-Age=3600; Secure; HttpOnly"))
            }
            return when (path) {
                "sessions:login" -> tokens(Regex("\"identifier\":\"(\\w+)\"").find(bodies.last())!!.groupValues[1])
                "sessions:logout" -> { user?.let { ended += it }; Reply() }
                else -> {
                    beforeRefresh()
                    if (status != 0) Reply(status = status)
                    else if (user == null || user in ended || latest[user] != sent) Reply(status = 401)
                    else tokens(user).also { afterRefresh() }
                }
            }
        }
    }

    private fun session(ward: Ward, store: WardSessionStore? = this.store) =
        WardSession("https://api.test/gateway", "app", ward.client, store = store)

    private fun stored() = store.load(scope)?.decodeToString()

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
        val session = WardSession("https://api.test/gateway", "app", ward.client, store = object : WardSessionStore by store {
            override fun save(scope: String, value: ByteArray) {
                store.save(scope, value)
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
        assertTrue(store.values.isEmpty())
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
        ward.beforeRefresh = { entered.complete(Unit); withTimeout(3000) { release.await() } }
        val refresh = async(Dispatchers.Default) { session.refresh() }
        withTimeout(3000) { entered.await() }
        val logout = async(Dispatchers.Default) { session.logout() }
        withTimeout(3000) { while (session.expiresAtMs != null) yield() }
        release.complete(Unit)
        assertNull(refresh.await())
        logout.await()
        assertEquals(listOf("ada"), ward.ended)
        assertNull(stored())
    }

    @Test fun aFailingStoreDoesNotCostTheRunningSession(): Unit = runBlocking {
        val ward = Ward()
        var full = false
        val session = session(ward, object : WardSessionStore by store {
            override fun save(scope: String, value: ByteArray) {
                if (full) throw IOException("full")
                store.save(scope, value)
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

    /** The documented format, so that an app can hand over a session from before it used this SDK. */
    @Test fun resumesASessionThatTheAppSaved(): Unit = runBlocking {
        val ward = Ward()
        val before = session(ward, null)
        before.login(LoginRequest("ada"))
        val left = session(ward, null)
        left.login(LoginRequest("grace"))
        store.save(scope, """{"scope":"$scope","current":{"token":"ada-1","expiresAt":4102444800000},
            "signedOut":[{"token":"grace-2","expiresAt":4102444800000}]}""".encodeToByteArray())
        val session = session(ward)
        assertEquals("access-ada-3", session.restore()?.accessToken)
        assertEquals(listOf("grace"), ward.ended)
        assertEquals("""{"scope":"$scope","current":{"token":"ada-3"""", stored()?.substringBefore(",\"expiresAt"))
        assertFalse(stored()!!.contains("grace"))
    }

    @Test fun scopesAreTheAddressAndTheApp(): Unit = runBlocking {
        for (url in listOf("https://api.test/gateway", "https://api.test/gateway/", "HTTPS://API.test:443/gateway")) {
            store.values.clear()
            WardSession(url, "APP", Ward().client, store = store).login(LoginRequest("ada"))
            assertEquals(setOf(scope), store.values.keys, url)
        }
        store.values.clear()
        WardSession("https://api.test/", "app", Ward().client, store = store).login(LoginRequest("ada"))
        assertEquals(setOf("https://api.test app"), store.values.keys)
    }

    /** Holds back the answers to refreshes. */
    private class Gate(ward: Ward) {
        val rotated = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        init { ward.afterRefresh = { rotated.complete(Unit); release.await() } }
    }

    private suspend fun eventually(condition: () -> Boolean) = withTimeout(3000) { while (!condition()) delay(1) }

    @Test fun aCancelledCallerDoesNotLoseTheRotatedToken(): Unit = runBlocking {
        val ward = Ward()
        val session = session(ward)
        session.login(LoginRequest("ada"))
        val gate = Gate(ward)
        val caller = async(Dispatchers.Default) { session.refresh() }
        gate.rotated.await()
        // Returns while the answer is still held back.
        withTimeout(3000) { caller.cancelAndJoin() }
        gate.release.complete(Unit)
        eventually { stored()!!.contains("ada-2") }
        assertEquals("access-ada-2", session.accessToken())
        assertEquals("access-ada-3", session.refresh()?.accessToken)
        assertEquals("access-ada-4", session(ward).restore()?.accessToken)
    }

    @Test fun otherWaitersShareTheRefreshOfACancelledCaller(): Unit = runBlocking {
        val ward = Ward()
        val session = session(ward)
        session.login(LoginRequest("ada"))
        val gate = Gate(ward)
        val first = async(Dispatchers.Default) { session.refresh() }
        gate.rotated.await()
        val others = List(4) { async(start = CoroutineStart.UNDISPATCHED) { session.refresh() } }
        others.last().cancel()
        withTimeout(3000) { first.cancelAndJoin() }
        assertTrue(others.first().isActive)
        gate.release.complete(Unit)
        assertEquals(listOf<String?>("access-ada-2", "access-ada-2", "access-ada-2"), others.dropLast(1).awaitAll().map { it?.accessToken })
        assertEquals(2, ward.bodies.size)
    }

    @Test fun aCancelledRestoreStoresTheRotatedToken(): Unit = runBlocking {
        val ward = Ward()
        session(ward).login(LoginRequest("ada"))
        val gate = Gate(ward)
        val session = session(ward)
        val first = async(Dispatchers.Default) { session.restore() }
        gate.rotated.await()
        val second = async(start = CoroutineStart.UNDISPATCHED) { session.restore() }
        withTimeout(3000) { first.cancelAndJoin() }
        gate.release.complete(Unit)
        assertEquals("access-ada-2", second.await()?.accessToken)
        assertEquals("access-ada-2", session.accessToken())
        assertEquals("access-ada-3", session(ward).restore()?.accessToken)
    }

    /** With the caller of the refresh gone as well as with it waiting. */
    @Test fun theLateAnswerOfARefreshChangesNothingAfterASignOutOrSignIn(): Unit = runBlocking {
        for (cancelled in listOf(true, false)) for (restoring in listOf(true, false)) for (change in listOf("logout", "clear", "login")) {
            val case = "$change, restoring $restoring, cancelled $cancelled"
            store.values.clear()
            val ward = Ward()
            var session = session(ward)
            session.login(LoginRequest("ada"))
            if (restoring) session = session(ward)
            val gate = Gate(ward)
            val caller = async(Dispatchers.Default) { if (restoring) session.restore() else session.refresh() }
            gate.rotated.await()
            if (cancelled) withTimeout(3000) { caller.cancelAndJoin() }
            val changing = async(start = CoroutineStart.UNDISPATCHED) {
                when (change) {
                    "logout" -> session.logout()
                    "clear" -> session.clear()
                    else -> session.login(LoginRequest("grace"))
                }
            }
            if (change != "logout") changing.await() else eventually { "\"current\"" !in stored().orEmpty() }
            gate.release.complete(Unit)
            changing.await()
            if (!cancelled) caller.await()
            delay(20)
            if (change == "login") {
                assertEquals("access-grace-3", session.accessToken(), case)
                assertTrue("grace-3" in stored()!! && "ada" !in stored()!!, case)
            } else {
                assertNull(session.accessToken(), case)
                assertNull(stored(), case)
                assertEquals(if (change == "logout") setOf("ada") else emptySet(), ward.ended.toSet(), case)
            }
        }
    }

    @Test fun cancellingASignInStillCancelsItsRequest(): Unit = runBlocking {
        val sent = CompletableDeferred<Unit>()
        val ended = CompletableDeferred<Throwable?>()
        val session = WardSession("https://api.test/gateway", "app", mock {
            sent.complete(Unit)
            try { awaitCancellation() } catch (e: CancellationException) { ended.complete(e); throw e }
        }, store = store)
        val login = async(Dispatchers.Default) { session.login(LoginRequest("ada")) }
        sent.await()
        withTimeout(3000) { login.cancelAndJoin(); ended.await() }
        assertNull(session.accessToken())
    }
}
