package dev.luminyra.ward

import io.ktor.client.HttpClient
import io.ktor.client.plugins.HttpTimeout
import io.ktor.client.plugins.cookies.HttpCookies
import io.ktor.network.selector.SelectorManager
import io.ktor.network.sockets.*
import io.ktor.utils.io.*
import kotlin.test.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.io.IOException

/** The platform's own HTTP client against raw sockets on this machine. */
class TransportTest {
    private class Request(val head: String, val body: String) {
        val path = head.substringAfter(' ').substringBefore(' ')
        fun header(name: String) = head.lines().firstOrNull { it.startsWith("$name:", ignoreCase = true) }?.substringAfter(':')?.trim()
    }

    /** A null answer drops the connection. */
    private fun serve(answer: suspend (Request) -> String?, test: suspend CoroutineScope.(url: String, seen: List<Request>, gone: Channel<Unit>) -> Unit) =
        runBlocking {
            val selector = SelectorManager(Dispatchers.Default)
            val server = aSocket(selector).tcp().bind("127.0.0.1", 0)
            val seen = mutableListOf<Request>()
            val gone = Channel<Unit>(Channel.UNLIMITED)
            val serving = launch(Dispatchers.Default) {
                while (true) {
                    val socket = server.accept()
                    launch {
                        val input = socket.openReadChannel()
                        val output = socket.openWriteChannel()
                        try {
                            while (true) {
                                var line = input.readLine() ?: break
                                val head = buildString {
                                    while (line.isNotEmpty()) {
                                        appendLine(line)
                                        line = input.readLine() ?: ""
                                    }
                                }
                                val length = Request(head, "").header("Content-Length")?.toInt() ?: 0
                                val request = Request(head, input.readByteArray(length).decodeToString())
                                seen += request
                                val watch = launch {
                                    try { input.awaitContent() } catch (_: IOException) {}
                                    if (input.isClosedForRead) gone.send(Unit)
                                }
                                val reply = answer(request) ?: break
                                watch.cancelAndJoin()
                                output.writeStringUtf8(reply)
                                output.flush()
                            }
                        } catch (_: IOException) {
                        } finally {
                            socket.close()
                        }
                    }
                }
            }
            try {
                withTimeout(20_000) { test("http://127.0.0.1:${(server.localAddress as InetSocketAddress).port}", seen, gone) }
            } finally {
                serving.cancel()
                server.close()
                selector.close()
            }
        }

    private fun reply(body: String, status: String = "200 OK", vararg headers: String) =
        (listOf("HTTP/1.1 $status", "Content-Length: ${body.length}") + headers).joinToString("\r\n", postfix = "\r\n\r\n") + body

    @Test fun cookieGoesToRefreshAndLogoutOnly() = serve({
        reply("""{"accessToken":"user","accessTokenExpireTime":"2100-01-01T00:00:00Z"}""", "200 OK",
            "Set-Cookie: tracking=1; Path=/; Expires=Wed, 01 Jan 2098 00:00:00 GMT",
            "Set-Cookie: __Host-ward_rt_app=c; Path=/; Max-Age=3600; HttpOnly; Secure; SameSite=Strict")
    }) { url, seen, _ ->
        val session = WardSession(url, "app")
        session.login(LoginRequest("ada", "secret"))
        session.client.getProfile()
        session.refresh()
        session.logout()
        WardClient(url, "app").refresh()
        assertEquals(listOf(null, null, "__Host-ward_rt_app=c", "__Host-ward_rt_app=c", null), seen.map { it.header("Cookie") })
        assertEquals("""{"identifier":"ada","password":"secret"}""", seen[0].body)
        assertEquals("application/json", seen[0].header("Content-Type"))
        assertEquals("Bearer user", seen[1].header("Authorization"))
    }

    @Test fun neverRepeatsAWrite() = serve({ if (it.path == "/v1/me") reply("{}") else null }) { url, seen, _ ->
        val client = WardClient(url, "app", { "user" })
        // The second request finds a connection to reuse, which OkHttp would replace without asking.
        client.getProfile()
        assertFailsWith<IOException> { client.setUsername(SetUsernameRequest("ada")) }
        delay(200)
        assertEquals(1, seen.count { it.path == "/v1/me:setUsername" })
    }

    @Test fun redirectsAreAnswers() = serve({ reply("", "307 Temporary Redirect", "Location: /elsewhere") }) { url, seen, _ ->
        assertEquals(307, assertFailsWith<HttpError> { WardClient(url, "app").login() }.status)
        assertEquals(1, seen.size)
    }

    @Test fun cancellationEndsTheRequest() = serve({ awaitCancellation() }) { url, seen, gone ->
        val call = async { WardClient(url, "app").login() }
        while (seen.isEmpty()) delay(5)
        call.cancel()
        assertFailsWith<CancellationException> { call.await() }
        gone.receive()
    }

    @Test fun offlineAndLimitsAreIOExceptions() = serve({ awaitCancellation() }) { url, _, _ ->
        assertFailsWith<IOException> { WardClient("http://127.0.0.1:1", "app").login() }
        val hasty = platformHttpClient().config { install(HttpTimeout) { requestTimeoutMillis = 100 } }
        assertFailsWith<IOException> { WardClient(url, "app", httpClient = hasty).login() }
        hasty.close()
    }

    @Test fun refusesAClientThatKeepsCookies() {
        val http = HttpClient(platformHttpClient().engine) { install(HttpCookies) }
        assertFailsWith<IllegalArgumentException> { WardClient("https://api.test", "app", httpClient = http) }
        http.close()
    }
}
