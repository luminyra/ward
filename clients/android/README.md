# Ward for Kotlin and Android

Sign in, manage factors, passkeys, sessions, identities, push tokens and the current account.

## Local integration

This standalone Kotlin/JVM library uses JDK 17 and Kotlin 2.5.0. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../ward/clients/android") { name = "luminyra-ward" }
```

In the application module's `build.gradle.kts`, use the local dependency with Maven Central enabled.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-ward:local")
}
```

For Android, OkHttp 5.5.1 requires compile SDK 37 or newer. We tested the following single-module setup with SDK 37.1. If your root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 24 }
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
Keep one client per session. It retains the app-specific secure HttpOnly refresh cookie in memory and sends it only for `refresh` and `logout`. After login or refresh, update the access token returned by your provider. A process restart loses the cookie.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures can throw `IOException`. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries.

## Contract

The generated [WardClient and models](src/main/kotlin/dev/luminyra/ward/WardClient.kt) follow ProtoJSON. Pass 64-bit integers as decimal strings. Review user permissions before changing the [RPC list](../rpc.json). After editing that list or the [service definitions](../../api/proto/), regenerate from `clients/android`.

```sh
cd tool
npm install
npm run generate
npm run check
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

Create a session with `WardSession(endpoint, appId)`. Code and passkey flows use `signInWithCode` and `signInWithPasskey`. Pass `session::accessToken` to other clients. It returns null during a pending challenge or after sign-out. Concurrent readers share a refresh when the access token has at most 60 seconds remaining. Use `refresh(organizationId)` to select an organization or force renewal. A refresh rejected with HTTP 401 or 403 clears the session and throws. Business calls are never automatically replayed.

Cancel the old account's work before switching users. `logout()` detaches local credentials immediately and requests revocation. `clear()` only detaches them locally. Starting a login replaces the in-memory identity even if the new login fails. A late refresh cannot replace a newer identity's tokens or cookies.

## Tests

From the Luminyra workspace root run `tug dev run -C ward/clients/android -- gradle test`. Tests use a simulated transport and require no credentials.
