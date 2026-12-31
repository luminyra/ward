# Ward for Kotlin, Android and iOS

Sign in, manage factors, passkeys, sessions, identities, push tokens and the current account.

## Local integration

This Kotlin Multiplatform library runs on the JVM, Android 8 (API 26) or newer, and iOS on arm64 devices and simulators. It is built with JDK 17, Kotlin 2.5.0, Ktor 3.6.3 and Android Gradle Plugin 9.5.3, so the build needs the Android SDK, also for a JVM app. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../ward/sdk/kotlin") { name = "luminyra-ward" }
```

Keep the name, which tells the SDKs of different services apart. In the module's `build.gradle.kts`, use the local dependency with Google's Maven repository and Maven Central enabled. In a multiplatform module it belongs to `commonMain`.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-ward:local")
}
```

An Android app needs compile SDK 37 or newer. If its root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 26 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.ward.*

suspend fun example(endpoint: String, token: suspend () -> String?, appId: String): User {
    val client = WardClient(endpoint, appId, token)
    return client.getProfile()
}
```

Supply the public app ID for `X-Ward-App`. Use `login` or `signInWithCode` to start a session. If the result has `secondFactor`, complete that challenge before installing the access token.
Keep one client per session. It retains the app-specific secure HttpOnly refresh cookie in memory and sends it only for `refresh` and `logout`. After login or refresh, update the access token returned by your provider. A process restart loses the cookie. [Managed sessions](#managed-sessions) can keep it.

Coroutine cancellation cancels the underlying HTTP call, except for a refresh of a [managed session](#managed-sessions). Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures throw `kotlinx.io.IOException`, which is `java.io.IOException` on the JVM and Android. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. Requests go through OkHttp on the JVM and Android and through URLSession on iOS. You can pass a Ktor `HttpClient` of your own, without the `HttpCookies` and `HttpRedirect` plugins. If it has `HttpTimeout`, its limits apply instead.

## Contract

The generated [WardClient and models](src/commonMain/kotlin/dev/luminyra/ward/WardClient.kt) follow ProtoJSON. Pass 64-bit integers as decimal strings. Review user permissions before changing the [RPC list](../../sdk/contract/rpc.json). After editing that list or the [service definitions](../../api/proto/), regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Managed sessions

For automatic renewal, let `WardSession` own login, verification, refresh and logout. Use its `client` for ordinary operations. The raw client cannot access the session’s private refresh cookie.

```kotlin
suspend fun signIn(session: WardSession, request: LoginRequest,
                   challenge: suspend (SecondFactor) -> VerifyFactorRequest): User {
    val result = session.login(request)
    result.secondFactor?.let { session.verifyFactor(challenge(it)) }
    return session.client.getProfile()
}
```

Create a session with `WardSession(endpoint, appId)`. Code and passkey flows use `signInWithCode` and `signInWithPasskey`. Pass `session::accessToken` to other clients. It returns null during a pending challenge or after sign-out. Concurrent readers share a refresh when the access token has at most 60 seconds remaining. Use `refresh(organizationId)` to select an organization or force renewal. A refresh rejected with HTTP 401 clears the session and throws. Any other failure keeps it. Business calls are never automatically replayed.

Each refresh token works once. When a caller of `accessToken`, `refresh` or `restore` is cancelled after the refresh was sent, it returns at once, but the refresh completes, the new token is stored and other callers share it.

Cancel the old account's work before switching users. `logout()` detaches local credentials immediately and requests revocation. If ward cannot be reached it throws, and `finishLogout()` completes the sign-out later, for example when online again. `clear()` only detaches them locally. Starting a login replaces the in-memory identity even if the new login fails. A late refresh cannot replace a newer identity's tokens or cookies.

### Stay signed in across restarts

By default a session lives in memory only. Give it a store to keep the refresh token, encrypted by a key in the Android Keystore or in the iOS keychain. Use one `WardSession` per app and ward.

```kotlin
val session = WardSession(endpoint, appId,
    store = KeystoreSessionStore(File(context.noBackupFilesDir, "ward"))) // on iOS KeychainSessionStore()
val signedIn = session.restore() != null
```

Call `restore()` once at start. It returns null if the user has to sign in, and throws while ward cannot be reached, with the session still stored. Each new token is stored before you get the session. The stored session is removed by `logout()`, `clear()`, a new sign-in and a refresh that ward rejects with 401. A sign-out that did not reach ward stays stored apart, only to be completed by `restore()` or `finishLogout()`. For another storage, implement `WardSessionStore`. Its documentation has the format of the stored value, so that an app that already holds a refresh token can hand it over before the first `restore()`. The Swift client stores sessions in a format of its own.

## Tests

From the Luminyra workspace root run `tug dev run -C ward/sdk/kotlin -- gradle test`. Tests use a simulated transport and local sockets, and require no credentials. `sdk/contract/contract.sh kotlin` in the repository root also runs `ServerTest` against a real ward. On a Mac, `gradle -Pios.simulator=<name> iosSimulatorArm64Test` runs them on an iOS simulator that has already started. Without the name, Kotlin uses a mode that has no keychain, and `KeychainSessionStoreTest` fails.
