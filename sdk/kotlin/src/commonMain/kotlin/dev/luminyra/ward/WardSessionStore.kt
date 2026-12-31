package dev.luminyra.ward

import kotlin.time.Clock
import kotlinx.serialization.Serializable

internal fun now() = Clock.System.now().toEpochMilliseconds()

/**
 * Keeps one small secret value per scope across process restarts. The value lets its
 * holder act as the user, so an implementation must encrypt it and keep it out of
 * backups. Use one [WardSession] per store and scope.
 *
 * A scope names one app at one ward: the base URL without a slash at its end, a space and
 * the app ID in lower case, such as `https://auth.example.com 0190…`. The value is JSON in
 * UTF-8. An app that already holds a refresh token may save one before its first
 * [WardSession.restore], which then resumes that session:
 *
 * ```json
 * {"scope": "https://auth.example.com 0190…",
 *  "current": {"token": "…", "expiresAt": 1798675200000},
 *  "organizationId": "…",
 *  "signedOut": [{"token": "…", "expiresAt": 1798675200000}]}
 * ```
 *
 * `expiresAt` is in Unix milliseconds. All but `scope` may be missing. Sessions in
 * `signedOut` are only ended, by [WardSession.restore] or [WardSession.finishLogout].
 */
interface WardSessionStore {
    /** Null if there is none, or if it cannot be decrypted any more. */
    fun load(scope: String): ByteArray?
    /** Replaces the value as a whole. It must be durable on return. */
    fun save(scope: String, value: ByteArray)
    fun delete(scope: String)
}

/** A refresh token and the end of its life in Unix milliseconds. */
@Serializable
internal class RefreshCredential(val token: String, val expiresAt: Long) {
    val usable get() = token.isNotEmpty() && expiresAt > now()
    override fun toString() = "RefreshCredential([redacted])"
}

/** What a [WardSessionStore] holds. Signed-out sessions are only ever used to finish their sign-out. */
@Serializable
internal class StoredSessions(
    val scope: String,
    val current: RefreshCredential? = null,
    val organizationId: String? = null,
    val signedOut: List<RefreshCredential> = emptyList(),
) {
    override fun toString() = "StoredSessions([redacted])"
}
