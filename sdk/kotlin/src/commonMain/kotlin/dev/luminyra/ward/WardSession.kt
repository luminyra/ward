package dev.luminyra.ward

import io.ktor.client.HttpClient
import kotlin.concurrent.Volatile
import kotlin.time.Instant
import kotlinx.atomicfu.atomic
import kotlinx.atomicfu.locks.reentrantLock
import kotlinx.atomicfu.locks.withLock
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.IO
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.io.IOException
import kotlinx.serialization.encodeToString

/**
 * Session for a single user. Replacing an identity also replaces its refresh cookie.
 * It lives in memory unless [store] is given, KeystoreSessionStore on Android or
 * KeychainSessionStore on iOS.
 * Then call [restore] once at start. A failing store fails the call that needed it.
 */
class WardSession(
    private val baseUrl: String,
    private val appId: String,
    private val httpClient: HttpClient = defaultHttpClient(),
    private val refreshAheadMs: Long = 60_000,
    private val nowMs: () -> Long = ::now,
    private val store: WardSessionStore? = null,
) {
    init { require(refreshAheadMs >= 0) }

    private class Identity(val auth: WardClient) {
        val mutex = Mutex()
        @Volatile var tokens: Tokens? = null
        var organizationId: String? = null
    }

    private val current = atomic<Identity?>(null)
    private val scope = endpoint(baseUrl).toString().trimEnd('/') + " " + appId.lowercase()
    /** Orders changes of the stored value with changes of the identity. */
    private val storing = reentrantLock()
    /** Takes the place of the stored value where there is no store. */
    private var memory = StoredSessions(scope)
    private val restoring = Mutex()
    /** Refreshes run here, because a caller that gives up must not lose the rotated token. Idle, it holds nothing. */
    private val refreshes = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    /** Use for user operations. Call session lifecycle methods on WardSession itself. */
    val client = WardClient(baseUrl, appId, ::accessToken, httpClient)
    val expiresAtMs: Long? get() = current.value?.tokens?.accessTokenExpireTime?.millis()

    suspend fun login(input: LoginRequest) = begin { login(input) }
    suspend fun signInWithCode(input: SignInWithCodeRequest) = begin { signInWithCode(input) }
    suspend fun signInWithPasskey(input: SignInWithPasskeyRequest) = begin { signInWithPasskey(input) }
    /** Call it once [WardClient.getDeviceLogin] says approved. */
    suspend fun signInWithDevice(input: SignInWithDeviceRequest) = begin { signInWithDevice(input) }

    private suspend fun begin(action: suspend WardClient.() -> Tokens): Tokens {
        val identity = Identity(WardClient(baseUrl, appId, httpClient = httpClient))
        return identity.mutex.withLock {
            try {
                replace(identity)
                identity.install(identity.auth.action())
            } catch (e: Throwable) {
                drop(identity)
                throw e
            }
        }
    }

    suspend fun verifyFactor(input: VerifyFactorRequest): Tokens {
        val identity = checkNotNull(current.value)
        return identity.mutex.withLock {
            check(current.value === identity && identity.tokens?.secondFactor != null) { "No pending challenge" }
            identity.install(identity.auth.verifyFactor(input))
        }
    }

    private suspend fun Identity.install(response: Tokens): Tokens {
        val next = if (response.secondFactor != null) response.copy(accessToken = null) else response
        try {
            // The old refresh token is spent, so store the new one before anyone gets the session.
            stored {
                check(current.value === this) { "Session changed" }
                if (response.secondFactor == null) update(it, auth.http.credential, organizationId) else it
            }
        } finally {
            // A store that fails must not cost the running session.
            if (current.value === this) tokens = next
        }
        return next
    }

    private fun update(from: StoredSessions, credential: RefreshCredential?, organization: String? = null) =
        StoredSessions(scope, credential, organization.takeIf { credential != null }, from.signedOut)

    private suspend fun <T> stored(change: (StoredSessions) -> StoredSessions, result: (StoredSessions) -> T): T =
        withContext(Dispatchers.IO + NonCancellable) { storedNow(change, result) }

    private suspend fun stored(change: (StoredSessions) -> StoredSessions) = stored(change) {}

    private fun <T> storedNow(change: (StoredSessions) -> StoredSessions, result: (StoredSessions) -> T): T = storing.withLock {
        val before = if (store == null) memory else store.load(scope)?.let {
            runCatching { codec.decodeFromString<StoredSessions>(it.decodeToString()) }.getOrNull()
        }?.takeIf { it.scope == scope } ?: StoredSessions(scope)
        val after = change(before)
        when {
            after === before -> {}
            store == null -> memory = after
            after.current == null && after.signedOut.isEmpty() -> store.delete(scope)
            else -> store.save(scope, codec.encodeToString(after).encodeToByteArray())
        }
        result(after)
    }

    private suspend fun replace(identity: Identity) = withContext(Dispatchers.IO + NonCancellable) { install(identity) }

    private fun install(identity: Identity?) = storing.withLock {
        current.value = identity
        storedNow({ update(it, null) }) {}
    }

    private suspend fun drop(identity: Identity) = withContext(Dispatchers.IO + NonCancellable) {
        storing.withLock {
            // Ward refuses what is left in a store that fails here.
            if (current.compareAndSet(identity, null)) try {
                storedNow({ update(it, null) }) {}
            } catch (_: Exception) {}
        }
    }

    /**
     * Resume the stored session after a process restart. Null means that the user has to
     * sign in: nothing was stored, or ward refused it. Other failures keep it stored and
     * throw, so call again. Also completes sign-outs that did not reach ward.
     */
    suspend fun restore(): Tokens? {
        val tokens = restoring.handOver {
            // A sign-in that has begun wins.
            current.value?.let { active -> return active.mutex.withLock { active.tokens } }
            val saved = stored({ it }) { it }
            val credential = saved.current?.takeIf { it.usable }
            if (credential == null) {
                finishLogout()
                return null
            }
            val identity = Identity(WardClient(baseUrl, appId, httpClient = httpClient))
            identity.organizationId = saved.organizationId
            identity.auth.http.credential = credential;
            { resume(identity) }
        }
        finishLogout()
        return tokens
    }

    private suspend fun resume(identity: Identity): Tokens? = identity.mutex.withLock {
        if (!current.compareAndSet(null, identity)) return current.value?.tokens
        try {
            val fresh = identity.auth.refresh(RefreshRequest(identity.organizationId))
            if (current.value !== identity) return current.value?.tokens
            identity.install(fresh)
        } catch (e: HttpError) {
            if (e.status != 401) {
                current.compareAndSet(identity, null)
                throw e
            }
            drop(identity)
            null
        } catch (e: Throwable) {
            if (identity.tokens == null) current.compareAndSet(identity, null)
            throw e
        }
    }

    /**
     * Runs [prepare] under this lock and the refresh it returns in [refreshes]. That one goes on when
     * the caller is cancelled, and keeps the lock, so that nobody sends the spent token meanwhile.
     */
    private suspend inline fun Mutex.handOver(prepare: () -> suspend () -> Tokens?): Tokens? {
        lock()
        var running: Deferred<Tokens?>? = null
        try {
            val refresh = prepare()
            running = refreshes.async { try { refresh() } finally { unlock() } }
        } finally {
            if (running == null) unlock()
        }
        return running.await()
    }

    /** Retry sign-outs that did not reach ward, for example when online again. False if some remain. */
    suspend fun finishLogout(): Boolean {
        for (credential in stored({ it }) { it.signedOut }) {
            if (credential.usable) try {
                WardClient(baseUrl, appId, httpClient = httpClient).also { it.http.credential = credential }.logout()
            } catch (_: IOException) {
                return false
            }
            forget(credential.token)
        }
        return true
    }

    private suspend fun forget(token: String) = stored { from ->
        if (from.signedOut.none { it.token == token }) from
        else StoredSessions(scope, from.current, from.organizationId, from.signedOut.filter { it.token != token })
    }

    suspend fun accessToken(): String? = resolve(false, null)?.accessToken

    /**
     * A null organization keeps the last selected organization. Concurrent refreshes coalesce.
     * A cancelled caller returns at once, but a refresh that was sent completes and is stored.
     */
    suspend fun refresh(organizationId: String? = null): Tokens? = resolve(true, organizationId)

    private suspend fun resolve(force: Boolean, organization: String?): Tokens? {
        val identity = current.value ?: return null
        val observed = identity.tokens
        return identity.mutex.handOver {
            if (current.value !== identity) return null
            val active = identity.tokens ?: return null
            if (active.accessToken.isNullOrEmpty()) return null
            val now = nowMs()
            val expiry = active.accessTokenExpireTime?.millis()
            if (!force && (expiry == null || expiry - now > refreshAheadMs)) return active
            val selected = organization ?: identity.organizationId
            if (active !== observed && selected == identity.organizationId) return active
            if ((active.refreshTokenExpireTime?.millis() ?: Long.MAX_VALUE) <= now) {
                drop(identity)
                return null
            }
            { exchange(identity, selected) }
        }
    }

    private suspend fun exchange(identity: Identity, organizationId: String?): Tokens? {
        val fresh = try {
            identity.auth.refresh(RefreshRequest(organizationId))
        } catch (e: HttpError) {
            // Ward refuses a refresh for good with 401 only. A 403 is a wrong setup.
            if (e.status == 401) drop(identity)
            throw e
        }
        if (current.value !== identity) return null
        identity.organizationId = organizationId
        return identity.install(fresh)
    }

    /**
     * Detach immediately, then revoke using this identity's latest rotated cookie. If ward
     * cannot be reached this throws. The session stays signed out here, after a restart
     * too, and [finishLogout] or [restore] completes the sign-out.
     */
    suspend fun logout(): LogoutResponse? {
        val identity = current.getAndSet(null) ?: return null
        // Ward ends a session by any of its tokens, so a refresh still in flight does not matter.
        val leaving = identity.auth.http.credential
        try {
            stored { from ->
                val signedOut = (from.signedOut + listOfNotNull(leaving)).filter { it.usable }.takeLast(8)
                // A sign-in that has begun since owns the current entry.
                if (current.value == null) StoredSessions(scope, signedOut = signedOut)
                else StoredSessions(scope, from.current, from.organizationId, signedOut)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // Revoking the session makes a stored token useless as well.
        }
        val result = identity.mutex.withLock { identity.auth.logout() }
        if (leaving != null) try {
            forget(leaving.token)
        } catch (e: IOException) {
            // What a failing store keeps is revoked, and dropped by the next finishLogout.
        }
        return result
    }

    /** Forget the session here, in the store too, without telling ward. */
    fun clear() { install(null) }

    private fun String.millis() = Instant.parse(this).toEpochMilliseconds()
}
