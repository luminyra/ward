# @luminyra/ward

Registration, login, recovery, MFA, passkeys, profile, sessions, organizations and personal machines.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-ward-0.1.0.tgz
```

## Usage

```ts
import { WardSession, completeSignIn } from '@luminyra/ward'

const session = new WardSession({ baseUrl: '/ward', appId, onError: reportError })
const tokens = await session.client.login({ identifier, password })
session.accept(await completeSignIn(session.client, tokens, promptFactor))
const profile = await session.client.getProfile()
```

Every request includes `X-Ward-App`. Public calls include cookies. Configure
credentialed CORS for the app origin and allow the HttpOnly refresh cookie.
Authenticated calls use the bearer token. Use one `WardSession` per app, user
and organization. On a later page load call `await session.restore(signal)`
to resume via the cookie. The session keeps the access token in memory,
renews before expiry and coalesces simultaneous refreshes within this instance.
Canceling one waiter leaves other waiters running. Supply `session.accessToken`
to HTTP clients or `session.token` to Pier. Stop dependent clients before
switching accounts. `session.clear()` stops local work. `await session.logout()`
also calls the server and leaves local state cleared even on failure.

If a sign-out does not reach ward, `logout()` rejects and the session remembers
that in localStorage, without any token. It tries again when the browser is
online, and `restore()` completes the sign-out first and refuses to resume the
old session, also after a reload. A newer sign-in clears the mark and is never
signed out by it. Without localStorage pass a `logoutStorage` with `getItem`,
`setItem` and `removeItem`, or the mark lasts as long as the page.

Tabs of one app share the refresh cookie. Where the browser has Web Locks they
refresh, sign in and sign out one at a time, as ward ends a session whose
replaced token comes back too late.

The lower-level `WardClient` leaves renewal to the caller.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Contracts

The `Ward` type namespace follows ProtoJSON with lowerCamelCase,
decimal strings for 64-bit integers, Base64 bytes, enum names and timestamp
strings. Path fields are required. The server enforces business rules.

Review access and HTTP bindings before changing the shared user method
list in [sdk/contract/rpc.json](../../sdk/contract/rpc.json). Run `npm run generate` after
changing this list or the service's [protobuf contracts](../../api/proto).
The [generator](tool/generate.mjs) is the same file in every service.
Change it in [luminyra/.github](https://github.com/luminyra/.github/blob/main/sdk/generate.mjs)
and copy it over. Check in the generated source. `npm test` checks for drift, compiles the
package and its typed consumer, and runs mock transport tests. In the repository root,
`sdk/contract/contract.sh typescript` runs `test/server.test.mjs` against a real ward.

## Browser sign-in

In a secure context with WebAuthn JSON support, call
`new WardPasskeys(client).login(device, signal)` from a user gesture.
Use the authenticated client for `register(name, password, signal)`.
The browser manages the private key. Handle cancellation and offer an
alternative login method on browsers without WebAuthn JSON.

For a registered public OIDC client, install `oidc-client-ts` separately.
Use the exact discovery issuer and a registered callback without query
or fragment. Create the same configuration on the callback page.

```ts
import { wardOidc } from '@luminyra/ward'
import { UserManager } from 'oidc-client-ts'
const auth = wardOidc(UserManager, issuer, appId, location.origin + '/callback')
// On sign-in click
await auth.login()
// On the callback page
const user = await auth.callback()
```

The manager handles state, PKCE and renewal. Use `auth.manager.getUser()`
to read the latest user. Keep OIDC tokens separate from Ward cookie sessions.

For password or one-time-code sign-in, call `session.accept(await completeSignIn(session.client, tokens, promptFactor, signal))`.
The async prompt receives the challenge and signal. Return a TOTP or recovery code as a string, or null to cancel. An expired challenge requires a fresh sign-in.
