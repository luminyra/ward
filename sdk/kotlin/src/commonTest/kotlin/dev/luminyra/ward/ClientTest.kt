package dev.luminyra.ward

import kotlin.test.*
import kotlinx.coroutines.*

class ClientTest {
    private val base = "https://api.test/gateway"

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client, "app")
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            Reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429, "Retry-After" to "10")
        }
        val http = ServiceHttp(base, { "user" }, client, "app")
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun wardRefreshCookieIsSessionScoped() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = WardClient(base, "app", { "user" }, mock { request ->
            requests += request
            if (requests.size == 1) Reply("""{"accessToken":"private"}""",
                headers = arrayOf("Set-Cookie" to "__Host-ward_rt_app=session; Path=/; Secure; HttpOnly"))
            else Reply()
        })
        val result = client.login()
        assertEquals("private", result.accessToken)
        assertFalse(result.toString().contains("private"))
        client.refresh()
        client.getProfile()
        assertTrue(requests.all { it.headers["X-Ward-App"] == "app" })
        assertNull(requests[0].headers["Authorization"])
        assertNull(requests[1].headers["Authorization"])
        assertEquals("__Host-ward_rt_app=session", requests[1].headers["Cookie"])
        assertNull(requests[2].headers["Cookie"])
        assertEquals("Bearer user", requests[2].headers["Authorization"])
    }

    @Test fun singleRotationAndLogout() = runBlocking {
        val requests = mutableListOf<Sent>()
        val session = WardSession(base, "app", mock { req ->
            requests += req
            val n = requests.size
            val expires = if (n == 1) "1970-01-01T00:00:20Z" else "2100-01-01T00:00:20Z"
            Reply("""{"accessToken":"user$n","accessTokenExpireTime":"$expires"}""",
                headers = arrayOf("Set-Cookie" to "__Host-ward_rt_app=c$n; Path=/; Secure; HttpOnly"))
        })
        session.login(LoginRequest())
        assertEquals(setOf("user2"), List(16) { async { session.accessToken() } }.awaitAll().toSet())
        assertEquals(2, requests.size)
        session.client.getProfile()
        session.logout()
        assertEquals("__Host-ward_rt_app=c1", requests[1].headers["Cookie"])
        assertEquals("Bearer user2", requests[2].headers["Authorization"])
        assertEquals("__Host-ward_rt_app=c2", requests[3].headers["Cookie"])
        assertNull(session.accessToken())
    }

    @Test fun staleRefreshCannotReviveOrReadReplacement() = runBlocking {
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        var login = 0
        val session = WardSession(base, "app", mock { req ->
            if (req.url.encodedPath.endsWith(":refresh")) {
                entered.complete(Unit)
                withTimeout(3000) { release.await() }
                Reply("""{"accessToken":"stale"}""")
            } else Reply("""{"accessToken":"user${++login}"}""")
        })
        session.login(LoginRequest())
        val old = async { session.refresh() }
        withTimeout(3000) { entered.await() }
        session.login(LoginRequest())
        release.complete(Unit)
        assertNull(old.await())
        assertEquals("user2", session.accessToken())
    }

    @Test fun challengeAndFailedRenewalClearCredentials() = runBlocking {
        var calls = 0
        val session = WardSession(base, "app", mock { req ->
            when (++calls) {
                1 -> Reply("""{"secondFactor":{}}""")
                2 -> Reply("""{"accessToken":"user"}""")
                else -> Reply("{}", 401)
            }
        })
        session.login(LoginRequest())
        assertNull(session.accessToken())
        session.verifyFactor(VerifyFactorRequest())
        assertEquals("user", session.accessToken())
        assertFailsWith<HttpError> { session.refresh() }
        assertNull(session.accessToken())
    }

    @Test fun registersAnApnsTokenOnTheCurrentSession() = runBlocking {
        val requests = mutableListOf<Sent>()
        val session = WardSession(base, "app", mock { requests += it; Reply("""{"accessToken":"user"}""") })
        session.login(LoginRequest())
        session.client.setPushToken(SetPushTokenRequest("apns", "a1b2", "sandbox"))
        assertEquals("/gateway/v1/me:setPushToken", requests.last().url.encodedPath)
        assertEquals("Bearer user", requests.last().headers["Authorization"])
        assertEquals("""{"provider":"apns","token":"a1b2","environment":"sandbox"}""", requests.last().body)
    }

    @Test fun acceptsOnlyAProtectedCookieOfThisHost() = runBlocking {
        val name = "__Host-ward_rt_app"
        suspend fun kept(vararg cookies: String): String? {
            val client = WardClient(base, "app", httpClient = mock { Reply("{}", 200, *cookies.map { "Set-Cookie" to it }.toTypedArray()) })
            client.login()
            return client.http.credential?.token
        }
        assertEquals("a", kept("$name=a; path=/; secure; HTTPONLY; SameSite=Strict"))
        assertEquals("a", kept("other=1; Expires=Wed, 01 Jan 2098 00:00:00 GMT, $name=a; Path=/; Max-Age=60; Secure; HttpOnly, z=2"))
        assertEquals("a", kept("$name=a; Path=/; Expires=Wed, 01 Jan 2098 00:00:00 GMT; Secure; HttpOnly"))
        assertNull(kept("$name=a; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Secure; HttpOnly"))
        assertNull(kept("$name=a; Path=/; Secure"))
        assertNull(kept("$name=a; Path=/; HttpOnly"))
        assertNull(kept("$name=a; Path=/v1; Secure; HttpOnly"))
        assertNull(kept("$name=a; Path=/; Domain=api.test; Secure; HttpOnly"))
        assertNull(kept("$name=; Path=/; Max-Age=0; Secure; HttpOnly"))
        assertNull(kept("${name}2=a; Path=/; Secure; HttpOnly"))
    }

    @Test fun addressesAreHttpsOrLoopback() {
        for (url in listOf("http://api.test", "http://localhost.test", "http://localhost@api.test", "http://localhost\\@api.test",
            "https://u:p@api.test", "https://api.test/#a", "https://api.test/?a=1", "https://", "api.test", "ftp://api.test", "https:// api.test")) {
            assertFailsWith<IllegalArgumentException>(url) { WardClient(url, "app") }
        }
        for (url in listOf("https://api.test", "http://localhost:80/x/", "http://127.0.0.1:1", "http://[::1]:1")) WardClient(url, "app")
        assertEquals("a%2Fb%20c%3F", segment("a/b c?"))
        assertFailsWith<IllegalArgumentException> { segment("..") }
    }
}
