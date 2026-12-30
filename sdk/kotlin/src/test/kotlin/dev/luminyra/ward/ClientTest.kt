package dev.luminyra.ward

import kotlin.test.*
import kotlinx.coroutines.*
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client, "app")
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client, "app")
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun wardRefreshCookieIsSessionScoped() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = WardClient(base, "app", { "user" }, mock { request ->
            requests += request
            if (requests.size == 1) request.reply("""{"accessToken":"private"}""").newBuilder()
                .addHeader("Set-Cookie", "__Host-ward_rt_app=session; Path=/; Secure; HttpOnly")
                .build()
            else request.reply()
        })
        val result = client.login()
        assertEquals("private", result.accessToken)
        assertFalse(result.toString().contains("private"))
        client.refresh()
        client.getProfile()
        assertTrue(requests.all { it.header("X-Ward-App") == "app" })
        assertNull(requests[0].header("Authorization"))
        assertNull(requests[1].header("Authorization"))
        assertEquals("__Host-ward_rt_app=session", requests[1].header("Cookie"))
        assertNull(requests[2].header("Cookie"))
        assertEquals("Bearer user", requests[2].header("Authorization"))
    }

    @Test fun singleRotationAndLogout() = runBlocking {
        val requests = mutableListOf<Request>()
        val session = WardSession(base, "app", mock { req ->
            requests += req
            val n = requests.size
            val expires = if (n == 1) "1970-01-01T00:00:20Z" else "2100-01-01T00:00:20Z"
            req.reply("""{"accessToken":"user$n","accessTokenExpireTime":"$expires"}""").newBuilder()
                .addHeader("Set-Cookie", "__Host-ward_rt_app=c$n; Path=/; Secure; HttpOnly").build()
        })
        session.login(LoginRequest())
        assertEquals(setOf("user2"), List(16) { async { session.accessToken() } }.awaitAll().toSet())
        assertEquals(2, requests.size)
        session.client.getProfile()
        session.logout()
        assertEquals("__Host-ward_rt_app=c1", requests[1].header("Cookie"))
        assertEquals("Bearer user2", requests[2].header("Authorization"))
        assertEquals("__Host-ward_rt_app=c2", requests[3].header("Cookie"))
        assertNull(session.accessToken())
    }

    @Test fun staleRefreshCannotReviveOrReadReplacement() = runBlocking {
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        var login = 0
        val session = WardSession(base, "app", mock { req ->
            if (req.url.encodedPath.endsWith(":refresh")) {
                entered.complete(Unit)
                runBlocking { withTimeout(3000) { release.await() } }
                req.reply("""{"accessToken":"stale"}""")
            } else req.reply("""{"accessToken":"user${++login}"}""")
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
                1 -> req.reply("""{"secondFactor":{}}""")
                2 -> req.reply("""{"accessToken":"user"}""")
                else -> req.reply("{}", 401)
            }
        })
        session.login(LoginRequest())
        assertNull(session.accessToken())
        session.verifyFactor(VerifyFactorRequest())
        assertEquals("user", session.accessToken())
        assertFailsWith<HttpError> { session.refresh() }
        assertNull(session.accessToken())
    }
}
