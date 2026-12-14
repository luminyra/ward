<img align="right" src="https://images.luminyra.dev/luminyra/github/ward/logo.webp" alt="A brass lock cylinder with a grooved keyway and a matching teal-inlaid key." width="96" height="96">

# ward

ward signs users in for your apps. Each app gets its own pool of end users who sign up with an email address and a password. ward verifies their addresses, resets forgotten passwords, and issues short-lived access tokens that your app's API checks against ward's public keys.

ward is an API, not a login page. Each app builds its own sign-up and sign-in screens and calls ward over gRPC or HTTP/JSON, either from the browser or from its own backend.

- **One user pool per app.** An address registered in one app is unknown to the others, and a token issued for one app is rejected by the rest.
- **Browser or backend.** A browser names its app in a header and is held to the app's allowed origins. A backend authenticates with the app's secret key.
- **Refresh tokens that rotate.** Each refresh issues a new token. Replaying a used one ends the session, unless it was replaced within the last `tokens.refresh_reuse_grace`, 10 seconds by default, as when a response was lost or two tabs refreshed at once. Browsers keep the token in an `HttpOnly` cookie that page scripts cannot read.
- **Standard access tokens.** RFC 9068 JWTs signed with ES256, EdDSA or RS256 and published at `/.well-known/jwks.json`, so any JWT library can verify them.
- **No account enumeration.** Sign-up, verification resends and reset requests answer the same way, after the same time, whether or not an address is registered. The owner of an address gets an email instead.
- **Mail only for changes that happened.** Emails are written in the same transaction as the change that needs them, and delivered over SMTP, with retries, after it commits.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/ward/cover.webp" alt="A brass lock cylinder and its matching teal-inlaid key rest on a walnut tray." width="640"></p>

## Contents

- [When to use it](#when-to-use-it) · [Quick start](#quick-start) · [How it works](#how-it-works)
- [Calling ward from a browser](#calling-ward-from-a-browser) · [Calling ward from a backend](#calling-ward-from-a-backend) · [Verifying access tokens](#verifying-access-tokens)
- [API](#api) · [Configuration](#configuration) · [Operating ward](#operating-ward) · [Development](#development)

## When to use it

ward suits a handful of apps run by one owner that need email and password accounts without each app storing passwords. All apps must be served from subdomains of one site, such as `app.example.com` and `shop.example.com` next to ward at `auth.example.com`, because browsers send ward's session cookie only to same-site requests.

ward does not provide hosted login pages, OAuth or OpenID Connect redirect flows, social login, multi-factor authentication, or roles and permissions. If you need those, use a full identity provider such as Keycloak, Zitadel or Ory.

## Quick start

This runs ward, PostgreSQL and the [Mailpit](https://mailpit.axllent.org) mail catcher with Docker Compose. The image builds from a checkout of the Luminyra workspace, the parent of this directory, because ward uses the workspace's `go.work`. You also need OpenSSL, `curl` and `jq`.

```sh
make dev
```

The first run of `make dev` writes `deploy/ward.local.yaml`, a copy of [`deploy/ward.yaml`](deploy/ward.yaml) with a fresh database password, admin token and signing key, and gives PostgreSQL the same password; later runs keep them. ward listens on `127.0.0.1:8080` for HTTP and `127.0.0.1:9090` for gRPC, and Mailpit shows the mail at <http://127.0.0.1:8025>.

Create an app as the operator. A browser on `http://localhost:3000` may call ward for it, and the emails link to pages on the same origin:

```sh
base=http://localhost:8080
admin_token=$(sed -n 's/^admin_token: //p' deploy/ward.local.yaml)
admin=(-H "Authorization: Bearer $admin_token" -H 'Content-Type: application/json')

app=$(curl -s "${admin[@]}" -d '{"name":"Demo"}' "$base/v1/apps" | jq -r .appId)
curl -s "${admin[@]}" -d '{"allowedOrigins":["http://localhost:3000"]}' "$base/v1/apps/${app}:setAllowedOrigins"
curl -s "${admin[@]}" "$base/v1/apps/${app}:setEmailLinks" \
  -d '{"verifyEmailUrl":"http://localhost:3000/verify-email","resetPasswordUrl":"http://localhost:3000/reset-password"}'
```

Sign up a user, confirm the address with the token from the mailed link, and sign in:

```sh
user=(-H "X-Ward-App: $app" -H 'Content-Type: application/json')

curl -s "${user[@]}" "$base/v1/users:register" -d '{"email":"ada@example.test","password":"correct horse battery"}'
token=$(curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text | grep -o 'token=[^[:space:]]*' | cut -d= -f2)
curl -s "${user[@]}" "$base/v1/users:verifyEmail" -d "{\"token\":\"$token\"}"
curl -si "${user[@]}" "$base/v1/sessions:login" -d '{"email":"ada@example.test","password":"correct horse battery"}'
```

The login response carries the access token in its body and the refresh token in a `Set-Cookie` header. Stop everything with `docker compose --file deploy/compose.yaml --profile dev down -v`.

## How it works

The **operator** holds the `admin_token` and manages apps through the admin API. An **app** has:

- an ID, a UUID that clients send and access tokens carry as their audience
- the browser origins allowed to call ward for it
- the pages that ward's emails link to
- any number of secret keys for its backend

Each **user** belongs to one app and is identified by an email address, compared without regard to case. A user signs up, proves the address with a mailed link, and signs in to start a **session**. A session yields a short-lived access token and a refresh token. The refresh token keeps the session alive for `tokens.refresh_ttl` after each use, up to `tokens.session_ttl` in total.

ward stores no secret in a form it could give back. Passwords are hashed with Argon2id. Secret keys, refresh tokens and the tokens in emailed links are stored as SHA-256 digests. Logs never contain request fields.

## Calling ward from a browser

Send the app ID in the `X-Ward-App` header and include credentials, so the browser stores and sends the session cookie:

```js
const ward = "https://auth.example.com";
const headers = { "Content-Type": "application/json", "X-Ward-App": APP_ID };

async function login(email, password) {
  const res = await fetch(`${ward}/v1/sessions:login`, {
    method: "POST", headers, credentials: "include",
    body: JSON.stringify({ email, password }),
  });
  if (!res.ok) throw await res.json();
  return res.json(); // { accessToken, accessTokenExpireTime, refreshTokenExpireTime }
}

async function refresh() {
  const res = await fetch(`${ward}/v1/sessions:refresh`, { method: "POST", headers, credentials: "include" });
  return res.ok ? res.json() : null; // null: sign in again
}
```

Refresh shortly before `accessTokenExpireTime`. A replaced refresh token still works for `tokens.refresh_reuse_grace`, 10 seconds by default, so a retry after a lost response, or two tabs refreshing with the same cookie, keep the session; a replaced token used later ends it. Sign out with `POST /v1/sessions:logout`, which also clears the cookie.

The cookie is named `__Host-ward_rt_<app ID>` and is `Secure`, `HttpOnly` and `SameSite=Strict`. Browsers accept it only over HTTPS, except on `localhost`.

## Calling ward from a backend

Issue a secret key for the app and keep it in the backend's secret store:

```sh
curl -s "${admin[@]}" -d '{}' "$base/v1/apps/${app}/secretKeys"  # {"secretKey":{...},"secret":"sk_..."}
```

Send it as a bearer token, and pass the end user's address in `X-Ward-Client-IP` so that ward limits each user rather than your backend as a whole. ward believes that header only from callers with a secret key.

```sh
curl -s -H "Authorization: Bearer $secret" -H "X-Ward-Client-IP: 203.0.113.7" -H 'Content-Type: application/json' \
  "$base/v1/sessions:login" -d '{"email":"ada@example.test","password":"correct horse battery"}'
```

Over gRPC, send the same values as `authorization` and `x-ward-client-ip` metadata. Backends get the refresh token in the response body and send it back in the `refreshToken` field of Refresh and Logout.

## Verifying access tokens

Your app's API checks each request's access token with ward's public keys; it does not call ward per request. With [seal](https://github.com/luminyra/seal), build one verifier at startup. It caches the keys and fetches them again when a token names a new one, so key rotation needs nothing from your app:

```go
verifier, err := seal.NewVerifier(seal.VerifierConfig{
    Issuer:   "https://auth.example.com",
    Audience: []string{appID}, // tokens issued for your other apps are rejected
    Keys:     seal.JWKS("https://auth.example.com/.well-known/jwks.json", seal.JWKSConfig{}),
})
if err != nil {
    return err
}
```

Then let the middleware check every request, and read the user from the context:

```go
// A gRPC or trans service: methods declared public skip the check.
unary, stream := mw.ServerChain(mw.Recover(logger),
    mw.Authenticate(verifier.Authenticate), mw.Authorize(seal.RequireScopes))

// A plain net/http handler: requests without a valid token get 401.
handler = verifier.HTTP(handler)

// In the handler:
claims, _ := seal.FromContext(ctx)
userID := claims.Subject // key your app's own tables by it
```

`mw` is [`trans/rpc/mw`](https://github.com/luminyra/trans). To include the user ID in your logs, add `seal.LogAttrs` to an [obs](https://github.com/luminyra/obs) log handler. Any other JWT library works the same way: fetch the JWKS, then check the signature, `iss`, `aud` and `exp`.

| Claim | Value |
|---|---|
| `iss` | The `issuer` setting |
| `sub` | The user ID |
| `aud` | The app ID |
| `exp`, `iat`, `jti` | Expiry, issue time and token ID |
| `sid` | The session ID |
| `email`, `email_verified` | The user's address, and whether it was confirmed |

The token header has `typ: at+jwt`. ward lets users sign in before they verify their address; check `email_verified` where it matters.

## API

The HTTP paths below map one to one onto three gRPC services in [`api/proto`](api/proto): `ward.user.v1.UserService` (`/v1/users:*`), `ward.session.v1.SessionService` (`/v1/sessions:*`) and `ward.app.v1.AppService` (`/v1/apps…`). Requests and responses are JSON with camelCase field names.

| Method and path | Who may call | Purpose |
|---|---|---|
| `POST /v1/users:register` | Browser, backend | Sign up. Answers `{}` whether or not the address is taken. |
| `POST /v1/users:verifyEmail` | Browser, backend | Confirm an address with the token from the link. |
| `POST /v1/users:resendVerificationEmail` | Browser, backend | Mail a new verification link. |
| `POST /v1/users:requestPasswordReset` | Browser, backend | Mail a password reset link. |
| `POST /v1/users:resetPassword` | Browser, backend | Set a new password with the token from the link, ending every session. |
| `POST /v1/sessions:login` | Browser, backend | Sign in with an email address and a password. |
| `POST /v1/sessions:refresh` | Browser, backend | Exchange a refresh token for new tokens. |
| `POST /v1/sessions:logout` | Browser, backend | End the session of a refresh token. |
| `POST /v1/apps`, `GET /v1/apps`, `GET /v1/apps/{app_id}` | Operator | Create, list and read apps. |
| `POST /v1/apps/{app_id}:setAllowedOrigins` | Operator | Set the browser origins of an app. |
| `POST /v1/apps/{app_id}:setEmailLinks` | Operator | Set the pages that emails link to. |
| `POST /v1/apps/{app_id}/secretKeys`, `GET` the same path | Operator | Issue and list secret keys. |
| `POST /v1/apps/{app_id}/secretKeys/{key_id}:revoke` | Operator | Revoke a secret key: at once on the instance that serves the call, within `auth_cache.secret_key_ttl` on the others. |
| `GET /.well-known/jwks.json` | Anyone | The public keys of access tokens. |
| `GET /livez`, `GET /readyz` | Anyone | Liveness, and readiness including the database. |

Errors are `application/problem+json` documents with a gRPC-style `code`. Validation errors list `fieldViolations` in their `details`, one for each bad field; ward's other errors carry an `ErrorInfo` there whose `reason` says what went wrong:

| Status | Reason | Meaning |
|---|---|---|
| 400 | | A field failed validation. Each violation names the field and its own reason, such as `TOO_SHORT`. |
| 400 | `UNKNOWN_APP` | The request names no app, or an unknown one. |
| 400 | `INVALID_TOKEN` | An emailed link is unknown, used or expired. |
| 401 | `INVALID_LOGIN` | Wrong address or password, or a disabled account. |
| 401 | `INVALID_REFRESH_TOKEN` | The refresh token is unknown, used, expired, or its session ended. |
| 401 | `INVALID_CREDENTIALS` | A bearer token that is neither a valid secret key nor the admin token. |
| 403 | | The caller may not use the method, or a browser origin is not allowed. |
| 404 | `APP_NOT_FOUND`, `SECRET_KEY_NOT_FOUND` | The operator named an app or key that does not exist. |
| 429 | `RATE_LIMITED` | Too many requests. Try again later. |

ward limits each client address to 60 requests a minute after a burst of 30, sign-in attempts to 10 an hour per account, and mail to 5 an hour per address after a burst of 3. Each instance keeps its own counts.

## Configuration

ward reads one YAML file, named by `-config`, and nothing else: no environment variable configures it. [`deploy/ward.yaml`](deploy/ward.yaml) lists every setting with its default and an explanation, and `ward -h` lists them too. An unknown key, such as a misspelling, stops ward at startup, as does an invalid value or a missing required setting; ward reports every problem at once, naming each by its key.

```yaml
issuer: https://auth.example.com
database:
  url: postgres://ward@db.internal:5432/ward
  password: secret
http:
  trusted_proxies: [10.0.0.0/8]
tokens:
  signing_keys: |
    -----BEGIN PRIVATE KEY-----
    ...
    -----END PRIVATE KEY-----
smtp:
  addr: smtp.example.com:587
  username: ward
  password: secret
  from: Ward <no-reply@example.com>
telemetry:
  otlp_endpoint: otel-collector:4317
```

The file holds ward's secrets too, so make it readable by ward's user alone. ward never logs their values.

| Setting | Default | Meaning |
|---|---|---|
| `issuer` | Required | ward's public URL, such as `https://auth.example.com`. Tokens carry it as `iss`. |
| `admin_token` | Empty | The operator's bearer token, at least 32 characters. Empty turns the admin API off. Secret. |
| `database.url` | Required | PostgreSQL connection URL, such as `postgres://ward@db:5432/ward`. Secret. |
| `database.password` | Empty | The database password, added to the URL. Secret. |
| `database.max_open_conns`, `max_idle_conns`, `conn_max_lifetime`, `conn_max_idle_time` | `20`, `10`, `30m`, none | Connection pool size and reuse. |
| `http.addr`, `grpc.addr` | `:8080`, `:9090` | Listen addresses. |
| `http.trusted_proxies` | Empty | CIDRs of reverse proxies whose `X-Forwarded-For` ward believes. |
| `tokens.signing_keys` | Required | PEM PKCS #8 private keys, as a YAML block: P-256, Ed25519, or RSA of 2048 bits or more. The first signs. Secret. |
| `tokens.access_ttl` | `15m` | Access token lifetime, at most `24h`. |
| `tokens.refresh_ttl` | `720h` | How long an unused session stays signed in. |
| `tokens.session_ttl` | `2160h` | The longest a session lasts, however often it is refreshed. |
| `tokens.refresh_reuse_grace` | `10s` | How long a replaced refresh token still works, at most `1m`. `0` ends the session on any reuse. |
| `smtp.addr`, `smtp.from` | Required | Mail server `host:port`, and the sender, such as `Ward <no-reply@example.com>`. |
| `smtp.security` | `starttls` | `starttls`, `tls` for implicit TLS, or `none` for a local relay only. |
| `smtp.username`, `smtp.password` | Empty | SMTP login. The password is secret. |
| `smtp.timeout` | `30s` | Time allowed for one delivery. |
| `smtp.local_name` | The host name | The name ward gives in `EHLO`. In a container the host name is the container ID; set a name that resolves to the sending address if the server checks it. |
| `rate_limits.client_ip` | `60/1m burst=30` | Calls per end-user address, an IPv6 address counting by its /64, written `rate/period burst=n`. |
| `rate_limits.login.per_source`, `per_account` | `10/1h burst=10`, `50/1h burst=50` | Sign-in attempts per account from one client address, and from all of them. A source stopped by `per_source` spends nothing more of `per_account`, so the owner signing in from elsewhere is locked out only when several sources join in. Calls with no client address count against `per_account` alone. |
| `rate_limits.mail.per_source`, `per_account` | `5/1h burst=3`, `10/1h burst=6` | Emails per address requested from one client address, and from all of them. |
| `rate_limits.max_keys` | `100000` | Keys each limit remembers. |
| `auth_cache.ttl`, `secret_key_ttl`, `capacity` | `30s`, `5s`, `10000` | How long apps and origin checks, and secret keys, are reused to identify callers, and how many entries each cache holds, unknown ones included. Changes made through one instance apply there at once and on the others after the TTL: a revoked key keeps working elsewhere for up to `secret_key_ttl`. |
| `log.level`, `log.format` | `info`, `json` | `debug`, `info`, `warn` or `error`; `json` or `text`. |
| `telemetry.otlp_endpoint` | Empty | OTLP/gRPC collector `host:port`. Empty exports nothing. |
| `telemetry.otlp_insecure` | `false` | Send to the collector without TLS. |
| `telemetry.trace_sample_ratio`, `metric_interval` | `1`, `30s` | Share of new traces recorded, and how often metrics are exported. |

## Operating ward

[`deploy/compose.yaml`](deploy/compose.yaml) runs ward and PostgreSQL, with ward configured by `deploy/ward.local.yaml` and PostgreSQL's password in `deploy/postgres-password`. For production, copy [`deploy/ward.yaml`](deploy/ward.yaml) to `ward.local.yaml` and fill it in: `issuer`, `admin_token`, `database.password`, `tokens.signing_keys` and `smtp`. Write the same database password to `postgres-password`, or point `database.url` at your own PostgreSQL. ward runs as user 65532, so make that user the owner of the configuration instead of widening its permissions:

```sh
sudo chown 65532 ward.local.yaml && chmod 400 ward.local.yaml
```

Put ward behind a TLS-terminating reverse proxy on a subdomain of your apps' site, and list the proxy in `http.trusted_proxies`. ward applies its database migrations at startup and deletes expired sessions and link tokens every hour. Every call gets a deadline of 10 seconds unless the caller asks for less.

**Logs, traces and metrics.** ward logs JSON to standard output: one record when it starts, with its configuration and the secrets masked; one per HTTP request, except health checks; one per RPC call, named `rpc call`, with its method, status code and duration, logged at `debug` when it succeeds, `info` when the caller made a mistake, `warn` when it ran out of time and `error` for a fault in ward; and one per email delivered, with its outbox ID and subject but not its recipient. Every record logged during a request carries its `trace_id` and `span_id`, and the calling app's `app.id`, so one search finds everything a request did; the email's record carries the trace of the request that sent it. A request's record logs the client's address as found through `http.trusted_proxies`, and durations are written as text, such as `1.5ms`. A 4xx response, such as a wrong password, logs at `info`, since it is the service working; only 5xx responses log at `error`. Values under keys such as `password`, `token` and `secret` are masked even if they reach a log call by mistake. Set `telemetry.otlp_endpoint` to send traces and metrics to an OpenTelemetry collector. A request's trace covers the HTTP request, the RPC it becomes, each SQL statement, and the email it sends, including its delivery by the relay.

**Rotating the signing key.** ward reads its keys at startup, and only the first key signs. To rotate without rejecting valid tokens:

1. Append a new key to `tokens.signing_keys` and restart ward. The JWKS now publishes it.
2. Once verifiers have refreshed their cached JWKS, move the new key to the front and restart. It now signs.
3. After the access token lifetime has passed, remove the old key and restart.

## Development

ward needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself. A standalone checkout builds once the Luminyra module versions that ward requires are released.

```sh
make dev          # Run ward, PostgreSQL and Mailpit with Compose
make run          # Run ward from source with deploy/ward.local.yaml, or CONFIG=<file>
make check        # Formatting, vet, unit tests and integration coverage, at least 90%
make integration  # Integration and end-to-end tests against PostgreSQL in Docker
make lint         # golangci-lint with .golangci.yml; needs golangci-lint v2, and is not part of check
make generate     # Regenerate the Go code under api/gen from api/proto
make image        # Build the ward:dev image
make help         # Every target
```

The code is organized by layer, with each layer split into the `app`, `user` and `session` modules:

```text
api/proto                  gRPC services with their HTTP bindings and access rules
cmd/ward                   the program
internal/domain            aggregates, value objects and repository interfaces
internal/application       commands and queries, each declaring the interfaces it needs from adapters
internal/adapter           requests going out: PostgreSQL repositories and migrations, Argon2id, mail staged in the outbox, access tokens
internal/port              requests coming in: gRPC servers, authentication, and the HTTP gateway's cross-origin policy and cookies
internal/ward              configuration and wiring with ioc, and the logger
pkg/clock, pkg/token       the clock, and opaque tokens stored as digests
pkg/usecase                the shape of command and query handlers
test/e2e                   end-to-end tests over HTTP and gRPC
```

## License

[MIT](LICENSE)
