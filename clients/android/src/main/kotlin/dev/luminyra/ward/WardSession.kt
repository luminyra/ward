package dev.luminyra.ward

import java.util.concurrent.atomic.AtomicReference
import kotlin.time.Instant
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import okhttp3.OkHttpClient

/** In-memory session for a single user. Replacing an identity also replaces its cookie jar. */
class WardSession(
    private val baseUrl: String,
    private val appId: String,
    private val httpClient: OkHttpClient = OkHttpClient(),
    private val refreshAheadMs: Long = 60_000,
    private val nowMs: () -> Long = System::currentTimeMillis,
) {
    init { require(refreshAheadMs >= 0) }

    private class Identity(val auth: WardClient) {
        val mutex = Mutex()
        @Volatile var tokens: Tokens? = null
        var organizationId: String? = null
    }

    private val current = AtomicReference<Identity?>()
    /** Use for user operations. Call session lifecycle methods on WardSession itself. */
    val client = WardClient(baseUrl, appId, ::accessToken, httpClient)
    val expiresAtMs: Long? get() = current.get()?.tokens?.accessTokenExpireTime?.millis()

    suspend fun login(input: LoginRequest) = begin { login(input) }
    suspend fun signInWithCode(input: SignInWithCodeRequest) = begin { signInWithCode(input) }
    suspend fun signInWithPasskey(input: SignInWithPasskeyRequest) = begin { signInWithPasskey(input) }

    private suspend fun begin(action: suspend WardClient.() -> Tokens): Tokens {
        val identity = Identity(WardClient(baseUrl, appId, httpClient = httpClient))
        return identity.mutex.withLock {
            current.set(identity)
            try {
                identity.install(identity.auth.action())
            } catch (e: Throwable) {
                current.compareAndSet(identity, null)
                throw e
            }
        }
    }

    suspend fun verifyFactor(input: VerifyFactorRequest): Tokens {
        val identity = checkNotNull(current.get())
        return identity.mutex.withLock {
            check(current.get() === identity && identity.tokens?.secondFactor != null) { "No pending challenge" }
            identity.install(identity.auth.verifyFactor(input))
        }
    }

    private fun Identity.install(response: Tokens): Tokens {
        check(current.get() === this) { "Session changed" }
        tokens = if (response.secondFactor != null) response.copy(accessToken = null) else response
        return checkNotNull(tokens)
    }

    suspend fun accessToken(): String? = resolve(false, null)?.accessToken

    /** A null organization keeps the last selected organization. Concurrent refreshes coalesce. */
    suspend fun refresh(organizationId: String? = null): Tokens? = resolve(true, organizationId)

    private suspend fun resolve(force: Boolean, organization: String?): Tokens? {
        val identity = current.get() ?: return null
        val observed = identity.tokens
        return identity.mutex.withLock {
            if (current.get() !== identity) return null
            val active = identity.tokens ?: return null
            if (active.accessToken.isNullOrEmpty()) return null
            val now = nowMs()
            val expiry = active.accessTokenExpireTime?.millis()
            if (!force && (expiry == null || expiry - now > refreshAheadMs)) return active
            val selected = organization ?: identity.organizationId
            if (active !== observed && selected == identity.organizationId) return active
            if ((active.refreshTokenExpireTime?.millis() ?: Long.MAX_VALUE) <= now) {
                current.compareAndSet(identity, null)
                return null
            }
            try {
                val fresh = identity.auth.refresh(RefreshRequest(selected))
                if (current.get() !== identity) return null
                identity.organizationId = selected
                identity.install(fresh)
            } catch (e: HttpError) {
                if (e.status == 401 || e.status == 403) current.compareAndSet(identity, null)
                throw e
            }
        }
    }

    /** Detach immediately, then revoke using this identity's latest rotated cookie. */
    suspend fun logout(): LogoutResponse? {
        val identity = current.getAndSet(null) ?: return null
        return identity.mutex.withLock { identity.auth.logout() }
    }

    fun clear() { current.set(null) }

    private fun String.millis() = Instant.parse(this).toEpochMilliseconds()
}
