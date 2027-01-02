<img align="right" src="https://images.luminyra.dev/luminyra/github/ward/logo-v5.webp" alt="A golden key in front of two account cards." width="96" height="96">

# ward

ward signs users in for your apps. Each app gets its own pool of end users, or shares another's so that one account signs in to both, and users sign up with an email address, a username or a phone number, and sign in with a password or a one-time code. ward verifies their addresses, resets forgotten passwords, lets signed-in users manage their accounts, and issues short-lived access tokens that your app's API checks against ward's public keys.

An app builds its own screens and calls ward over gRPC or HTTP/JSON, from the browser or from its own backend, or sends its users to [ward's login page](#signing-in-at-ward) as an OpenID Connect client, where one sign-in serves every app that shares their pool.

- **User pools.** Each app has its own users unless you say it shares another's. An account of one pool is unknown to the others, and a token issued for one app is rejected by the rest.
- **Email, username or phone.** An account can have one of each and signs in with any of them. Each app chooses which of them new users sign up with, or closes sign-up.
- **Passwords or one-time codes.** An app signs users in with a password, with a six-digit code mailed or texted to them, or either. Codes need no password at all.
- **Two-factor authentication.** Users turn on an authenticator app, and sign-ins then ask for its code, or one of the recovery codes that stand in for it.
- **Passkeys.** Users sign in with their device's fingerprint, face or PIN, with no password to type or to steal.
- **Single sign-on.** ward is an OpenID Provider: apps send users to its login page with the authorization code flow and PKCE, and a user signed in once is signed in to every app of the pool.
- **Google, Apple, WeChat and others.** ward's login page also signs users in with any OpenID Provider an app names, and with WeChat: by QR code on a computer, and inside WeChat's own browser.
- **MCP clients.** Claude Code and other clients of an MCP server register themselves, and sign a user in once the user allows it on ward's page.
- **Organizations and roles.** Your backend says which roles a user has in an app and in organizations such as your customers, and access tokens carry them. What a role allows stays your business.
- **Browser or backend.** A browser names its app in a header and is held to the app's allowed origins. A backend authenticates with the app's secret key.
- **Refresh tokens that rotate.** Each refresh issues a new token. Replaying a used one ends the session, unless it was replaced within the last `tokens.refresh_reuse_grace`, 10 seconds by default, as when a response was lost or two tabs refreshed at once. Browsers keep the token in an `HttpOnly` cookie that page scripts cannot read.
- **Standard access tokens.** RFC 9068 JWTs signed with ES256, EdDSA or RS256 and published at `/.well-known/jwks.json`, so any JWT library can verify them.
- **Self-service accounts.** Signed-in users rename themselves, change their password or email address, see and end their sessions, and delete their account.
- **Devices.** Native clients name their device and platform when they sign in. Each app decides what a sign-in on a second device of the same platform does: allow it, end the other session, or refuse it, and how many sessions a user may have open.
- **Push tokens.** A signed-in client registers its APNs, FCM or WNS token, and the app's backend reads every token of a user to send notifications.
- **A record of what happened.** Sign-ins, failed ones, password changes and more are kept for each user, with the address and User-Agent.
- **Webhooks.** Your backend is told, with a signed request, when a user is created, changed or deleted, when a session ends, for whatever reason, and when its push tokens change.
- **Users you already have.** The operator creates accounts with their Argon2id or bcrypt password hashes, so nobody has to reset anything.
- **In the reader's language.** Errors, emails and the login page come in English or Simplified Chinese, as the request's `Accept-Language` asks; on the login page the user may pick another, and light or dark.
- **Emails in your words.** Each app can reword any of ward's emails, in any language.
- **No account enumeration.** Sign-up, verification resends and reset requests answer the same way, after the same time, whether or not an address is registered. The owner of an address gets an email instead.
- **Mail only for changes that happened.** Emails are written in the same transaction as the change that needs them, and delivered over SMTP or through [bell](#mail-through-bell), with retries, after it commits. One whose link or code expired while it waited is not sent.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/ward/cover.webp" alt="A brass lock cylinder and its key rest on a wooden stand." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for sign-in, token refresh, account and device settings. Keep application secrets on the backend with the [Go SDK](sdk/go).

## Contents

- [When to use it](#when-to-use-it) · [Quick start](#quick-start) · [How it works](#how-it-works) · [Accounts](#accounts) · [Signing in with codes](#signing-in-with-codes) · [Two-factor authentication](#two-factor-authentication) · [Passkeys](#passkeys) · [Signing in from another device](#signing-in-from-another-device) · [Signing in at ward](#signing-in-at-ward)
- [Organizations and roles](#organizations-and-roles) · [Calling ward from a browser](#calling-ward-from-a-browser) · [Calling ward from a backend](#calling-ward-from-a-backend) · [Devices and push](#devices-and-push) · [Signed-in users](#signed-in-users) · [Machines](#machines) · [Verifying access tokens](#verifying-access-tokens) · [Hearing of changes](#hearing-of-changes) · [The web console](#the-web-console) · [Managing users and apps](#managing-users-and-apps) · [Wording the emails](#wording-the-emails) · [Languages](#languages)
- [API](#api) · [Configuration](#configuration) · [Operating ward](#operating-ward) · [Development](#development)

## When to use it

ward suits a handful of apps run by one owner that need user accounts without each app storing passwords or sending codes. Apps whose pages call ward's API must be served from subdomains of one site, such as `app.example.com` and `shop.example.com` next to ward at `auth.example.com`, because browsers send the cookie that keeps them signed in only to same-site requests. Apps that [sign users in at ward](#signing-in-at-ward) may be anywhere.

ward does not show consent screens for third-party apps, and it records who has which role without deciding what a role allows. If you need those, use a full identity provider such as Keycloak, Zitadel or Ory.

## Quick start

This runs ward, PostgreSQL, Redis and the [Mailpit](https://mailpit.axllent.org) mail catcher with Docker Compose. The image builds from a checkout of the Luminyra workspace, the parent of this directory, because ward uses the workspace's `go.work`. You also need OpenSSL, `curl` and `jq`.

```sh
make dev
```

The first run of `make dev` writes `deploy/ward.local.toml`, a copy of [`deploy/ward.toml`](deploy/ward.toml) with a fresh database password, admin token and signing key, and gives PostgreSQL the same password; later runs keep them. ward listens on `127.0.0.1:8080` for HTTP, `127.0.0.1:9090` for gRPC and `127.0.0.1:9100` for [metrics and probes](#operating-ward), and Mailpit shows the mail at <http://127.0.0.1:8025>.

Create an app as the operator. A browser on `http://localhost:3000` may call ward for it, and the emails link to pages on the same origin:

```sh
base=http://localhost:8080
admin_token=$(sed -n 's/^admin_token = "\(.*\)"/\1/p' deploy/ward.local.toml)
admin=(-H "Authorization: Bearer $admin_token" -H 'Content-Type: application/json')

app=$(curl -s "${admin[@]}" -d '{"name":"Demo"}' "$base/v1/apps" | jq -r .appId)
curl -s "${admin[@]}" -d '{"allowedOrigins":["http://localhost:3000"]}' "$base/v1/apps/${app}:setAllowedOrigins"
curl -s "${admin[@]}" "$base/v1/apps/${app}:setEmailLinks" \
  -d '{"verifyEmailUrl":"http://localhost:3000/verify-email","resetPasswordUrl":"http://localhost:3000/reset-password","changeEmailUrl":"http://localhost:3000/change-email"}'
```

Sign up a user, confirm the address with the token from the mailed link, and sign in:

```sh
user=(-H "X-Ward-App: $app" -H 'Content-Type: application/json')

curl -s "${user[@]}" "$base/v1/users:register" -d '{"email":"ada@example.test","password":"correct horse battery"}'
token=$(curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text | grep -o 'token=[^[:space:]]*' | cut -d= -f2)
curl -s "${user[@]}" "$base/v1/users:verifyEmail" -d "{\"token\":\"$token\",\"password\":\"correct horse battery\"}"
curl -si "${user[@]}" "$base/v1/sessions:login" -d '{"identifier":"ada@example.test","password":"correct horse battery"}'
```

The login response carries the access token in its body and the refresh token in a `Set-Cookie` header. Stop everything with `docker compose --file deploy/compose.yaml --profile dev down -v`.

### The first administrator

Administrators sign in to [Deck](https://github.com/luminyra/deck) at ward with the role `ward.admin` in its operator app. `ward bootstrap` makes both, with ward running or before it ever did:

```sh
docker compose --file deploy/compose.yaml exec ward \
  /ward bootstrap -config /etc/ward/ward.toml -console http://localhost:8083 -admin root
```

It prints a temporary password once and a starter `config.json` for Deck with ward at `/api/ward/`. Merge that service into your configuration if you already use Deck. The first sign-in asks for a password of the administrator's own. Run it again with another `-console` to register another address. An existing account keeps its password.

- **The app** has the ID `77617264-0000-8000-8000-636f6e736f6c` in every ward, signs nobody up, and cannot be deleted. Administrators create one another's accounts in the console. To use an app of your own instead, name it in [`console.app`](#configuration).
- **The last administrator** cannot be disabled, deleted or lose the role.
- **Locked out?** `ward bootstrap` with `-recover` gives the account a new temporary password, enables it, and removes its second factor, passkeys and connected providers. Whoever can read ward's configuration can do this, so guard it as you do the database.

A ward that is running may take up to `auth_cache.ttl` to notice a change to the app.

## How it works

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/ward/demo-v4.webp"><img src="https://images.luminyra.dev/luminyra/github/ward/demo-v4.webp" alt="After sign-in, ward issues an access token for the notes app. The notes API accepts it and the photos API rejects the audience." width="760"></a></p>

The **operator** holds the `admin_token` and manages apps and their users through the admin API, or signs in to the [web console](#the-web-console) as a user with the operator's role. An **app** has:

- an ID, a UUID that clients send and access tokens carry as their audience
- a [pool of users](#accounts), its own or shared with other apps, and the kinds of identifier that new users sign up with
- how users [sign in](#signing-in-with-codes): with a password, a one-time code or either
- the browser origins allowed to call ward for it
- the pages that ward's emails link to: one to verify an address, one to reset a password and one to confirm a new address. for a page that is not set, an app that [signs its users in at ward](#signing-in-at-ward) gets ward's own, and any other sends no such link and, without the last one, cannot change addresses
- optionally webhooks, where its backend and other services hear of changes to its users, of ended sessions and of changed push tokens
- optionally redirect URIs, which let it sign users in at [ward's login page](#signing-in-at-ward), and the [providers](#google-apple-and-other-providers) offered there, [WeChat](#wechat) among them
- a login policy, which says what a sign-in on another device does to the user's other sessions
- any number of secret keys for its backend

Each **user** belongs to a pool and has one or more [identifiers](#accounts). A user signs up, proves an address with a mailed link, and signs in to an app to start a **session** in it. A session yields a short-lived access token and a refresh token. The refresh token keeps the session alive for `tokens.refresh_ttl` after each use, up to `tokens.session_ttl` in total, unless the app [sets its own times](#sign-in-policies).

A password has at most 128 printable characters, at least 10 unless the app's pool [asks for another length](#sign-in-policies), and differs from what the account signs in with. Set `passwords.breach_check_url` to also refuse passwords known from data breaches, at sign-up, reset and change, with the validation reason `BREACHED`. ward then asks a range API such as [Pwned Passwords](https://haveibeenpwned.com/API/v3#PwnedPasswords), sending only the first five characters of the password's SHA-1 hash. Should the API not answer within 2 seconds, ward logs a warning and accepts the password. A pool can turn the check off.

ward stores no password or credential in a form it could give back. Passwords are hashed with Argon2id, but for the bcrypt hashes of [moved users](#moving-users-in) until they first sign in. The secrets that sign webhooks are stored as they are, since ward signs with them. The secrets of authenticator apps are encrypted with `factors.encryption_keys`, which the database never sees. Secret keys, refresh tokens, the tokens in emailed links and recovery codes are stored as SHA-256 digests, as one-time codes are to check them; a code is also in the queued email or text that carries it, until that is sent. Logs never contain request fields.

## Accounts

An account is named by its **identifiers**, at most one of each kind. They are unique within a pool, ignoring case, and the form of what a user types tells which kind it is:

| Kind | Form | How an account gets one |
|---|---|---|
| Email | Holds an `@` | Sign-up, change of email, or the operator |
| Username | 3 to 32 letters, digits, `.`, `-` or `_`, starting with a letter | Sign-up, a new account made with [WeChat](#wechat), `POST /v1/me:setUsername`, or the operator |
| Phone | E.164, with the country code: `+8613800138000` | [Signing in with a code](#signing-in-with-codes), `POST /v1/me:changePhone`, or the operator |

**Sign-up.** An app signs new users up with an email address unless told otherwise:

```sh
curl -s "${admin[@]}" -d '{"identifiers":["username","email"]}' "$base/v1/apps/${app}:setSignUp"
curl -s "${user[@]}" "$base/v1/users:register" -d '{"username":"countess","password":"correct horse battery"}'
```

No identifiers (`{"identifiers":[]}`) close sign-up: nobody can make an account by registering, with a code or, as with any kind an app leaves out, at the login page, which says to ask an administrator instead of linking to a sign-up form. The operator [creates accounts](#managing-users-and-apps). A [provider](#google-apple-and-other-providers) signs in only who has an account then, except WeChat with its `signUp`.

Registering with a password gives an address or a username, not both; a phone number is signed up with by [entering a code](#signing-in-with-codes) texted to it, as an address can be too. A taken username is refused with `USERNAME_TAKEN`, since usernames are chosen to be seen, while a taken address is answered like a new one. The setting limits sign-up only: every account signs in with whatever identifiers it has, and can add an address by [changing email](#signed-in-users). An account without an address gets no mail, so it cannot reset a forgotten password until it has one.

**Choosing usernames.** Users may change their username as often as they like, and one that is left is free at once. An app that shows usernames, for people to find or know each other by, can limit that:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setUsernamePolicy" \
  -d '{"changeInterval":"31536000s","hold":"7776000s","reserved":["admin","official"],"givenPrefix":"shop_"}'
```

The call replaces the whole policy, `usernamePolicy` of the app, and one without fields turns it off, as it is by default. Usernames are unique within a pool, so the policy is that of every app with the same `poolId`, as the [admission policy](#invitation-only-registration) is.

- **`changeInterval`** is the least time between a user's choice of a username and their next. An account without one chooses its first at any time, and that starts the time, as choosing one at sign-up does. A username that the operator or [WeChat](#wechat) sign-up gave the user does not: they may change it at once. Another case of the same letters is a change too. A change too soon is refused with `USERNAME_CHANGED_RECENTLY`, before the password is checked. `nextUsernameChangeTime` in the metadata of its `ErrorInfo` says when it is possible again. The user's own profile, `GET /v1/me`, has the same field, for an app to say so before it asks for anything. It may be past, and is left out when nothing makes the user wait.
- **`hold`** keeps a username from others once its owner left it, by changing it or by deleting the account, so that nobody can pose as them. To everyone else it is taken, `USERNAME_TAKEN`, the operator included. The former owner may have it again, when they may change theirs: a `hold` no longer than `changeInterval` is over before that. That of a deleted account comes back to nobody before the hold is over, not to the same person with a new account either. Until then ward keeps the username and the ID of who left it.
- **`reserved`** names, at most 1000, are compared ignoring case and refused with `USERNAME_RESERVED`. Whoever has one keeps it. The operator may give one to a user they [create](#managing-users-and-apps).
- **`givenPrefix`**, from v0.40.0, gives a username to every account made without one, whether by address, phone number, provider or the operator: the prefix and eight random letters and digits, such as `shop_k7m2q5xd`. The user may change it at once. Accounts made before get theirs within some ten minutes, and webhooks hear of it as `user.updated`. It is at most 16 letters, digits, `.`, `-` or `_`, starting with a letter. Without it, ward makes up usernames for [WeChat](#wechat) sign-ups alone.

ward applies the policy it has at the moment. A longer or shorter `hold` counts for the usernames that are held already, and none frees them. Those left while there was none are not held afterwards. ward notes when a user chooses a username without a `changeInterval` too, so one that is set later counts from there. Usernames chosen before migration `0005_username_policy` may be changed once at any time.

**Pictures.** An account has a `displayName` and a `picture`, both optional. ward stores no files: `picture` says where the picture is, in one of two forms, told apart by how it starts.

| `picture` | What it is |
|---|---|
| Starts with `https://` | A URL, of up to 2000 bytes, with a host and without a user name or password. ward takes no other scheme. |
| Anything else | A key that the app understands, such as of an object in its storage: up to 512 letters, digits, `.`, `-`, `_` and `~`, in segments between slashes, none of them empty, `.` or `..`. It means the same in a URL without escaping. |

The user sets it with `POST /v1/me:update`, the app's backend with `POST /v1/users/{user_id}:update`, and the operator when creating a user or with `:update`. A field left out stays as it is, and an empty one is cleared; at `/v1/me:update` alone, an empty or missing `displayName` clears the name unless `picture` is given. A new account can also take it [from a provider](#google-apple-and-other-providers).

- **Apps and their backends** get what was set, as it is, wherever they get the user: from the API and in [events](#hearing-of-changes). ward checks the form alone. A user may name any URL, or any key, another user's included, so give out keys that are safe to show, check who may read the object where it is served, and load URLs as you would any that users write.
- **OpenID Connect clients** expect a URL in the `picture` claim, so ward puts nothing else there. A URL is given as it is. For keys, tell ward where your app serves them, with `{key}` once in the path or query; without it, a user with a key has no `picture` claim:

  ```sh
  curl -s "${admin[@]}" "$base/v1/apps/${app}:setPictureURL" -d '{"pictureUrl":"https://cdn.example.com/{key}"}'
  ```

- **Access tokens** never carry it, nor the name.

Deleting a user removes the reference. The file is the app's to delete, when it hears `user.deleted`, which tells the user's ID and nothing else: keep the key with the user, or name the file after them. `user.updated` tells the new picture only.

**Sharing users between apps.** Create an app with the ID of another to give them one pool:

```sh
curl -s "${admin[@]}" -d '{"name":"Blog","shareUsersWith":"'"$app"'"}' "$base/v1/apps"
```

A user of either app signs in to both with one account. Each sign-in still starts a session of one app, with its own token audience, login policy, push tokens and emails. The account is shared as a whole: `/v1/me/sessions` lists the sessions of every app, changing or resetting the password ends them all, disabling or deleting the user takes effect everywhere, and each app's webhooks hear of every change to the user. That goes for the name and the picture too: one set in one app is the user's in all, so apps that share users agree on what their picture keys mean, and each sets its own `pictureUrl`. Deleting an app keeps the users while another app shares them. An app joins a pool when it is created and does not move later.

The API shares accounts, not sessions: signing in to one app through it does not sign the user in to the next. [Signing in at ward](#signing-in-at-ward) does.

### Invitation-only registration

Use the app management operation `POST /v1/apps/{app_id}:setSignUp` with
`{"identifiers":["email"],"admission":"invite_only"}`. Include the full list of allowed identifiers.
Omitting admission preserves its value. New apps default to `open`.
The legacy `closeSignUp` creation flag clears identifier sign-up only.
Use `closed` to stop all public account creation, including provider sign-up.
Neither policy changes existing account sign-in or operator imports.

**The policy belongs to the pool.** Apps that share users have
one admission policy, as an account made in one signs in to them all. Setting it
through one app sets it for every app with the same `poolId`, at once, and a new
app that shares users takes the policy of its pool. The kinds of identifier stay
each app's own.

Configure `WARD_BEACON_URL` with a trusted internal Beacon origin and
`WARD_BEACON_TOKENS` with a secret JSON object mapping each Ward app UUID to
its own Beacon invitation key. Restart Ward after changing these settings.
Ward does not start with tokens that are not such an object. It refuses to turn
on `invite_only` with `NO_INVITATION_KEY` while an app of the pool that takes
sign-ups has no key, and warns at startup of an app that is `invite_only` without
one: nobody can sign up there.
Pass `inviteCode` with password registration or code sign-in, or send the
`X-Invite-Code` header. Never put the code in a URL. A verified one-time
code is consumed even if admission fails, so request another one after
`INVITE_REQUIRED`, `INVITE_INVALID` or `INVITE_UNAVAILABLE`.
Ward's hosted provider flow asks for an invitation before creating an account.

Ward reserves a use at Beacon, then commits the new account together with a
record that the use is owed, and confirms it from that record right after, for as
long as Beacon takes to answer. No database connection waits for Beacon. Without
the account, Ward releases the use, and one whose release is lost lapses at
Beacon after a day. Whoever signs up again with the same address, number,
username or provider account gets the use back that they held. Once an account
exists, its use is never released.

Beacon can still refuse a confirmation for good: when it was away for more than a
day and others took the last use meanwhile, or when the user redeemed another
invitation in the app. The account stays, as its owner may be using it already.
Ward logs an error, `outbox: dead letter kept in the table`, which names the user,
the app and the reservation, and keeps the record:

```sql
SELECT seq, to_timestamp(dead / 1e9) AS refused, last_error FROM invitation_outbox WHERE dead IS NOT NULL;
```

Disable or delete the user if they should not have been admitted, or let them
stay, and delete the row. To have Ward ask Beacon again, set the row's `dead` to
`NULL` and `retry_at` to 0. Rows without `dead` wait for Beacon; their
`last_error` says why.

## Signing in with codes

An app signs users in by password unless told otherwise. Turn codes on, on their own or beside passwords:

```sh
curl -s "${admin[@]}" -d '{"methods":["password","code"]}' "$base/v1/apps/${app}:setSignIn"
curl -s "${admin[@]}" -d '{"identifiers":["email","phone"]}' "$base/v1/apps/${app}:setSignUp"
```

A sign-in then takes two calls. The first sends a six-digit code to an address or a number, and the second trades it for tokens, as a password sign-in returns them:

```sh
curl -s "${user[@]}" "$base/v1/sessions:sendCode" -d '{"identifier":"+8613800138000"}'
# {"challengeId":"…","expireTime":"…"}
curl -s "${user[@]}" "$base/v1/sessions:signInWithCode" -d '{"challengeId":"…","code":"042917"}'
```

- **Methods come first.** Every kind an app signs up needs a method that can sign it up: a phone number the code method, a username the password one. Turn the method on before adding the kind, and drop the kind before turning the method off. Without the password method, `/v1/users:register` fails with `SIGN_IN_METHOD_OFF`.
- **No separate sign-up.** An address or number without an account gets one at its first sign-in, verified and without a password, when the app's sign-up includes its kind. Where it does not, no code is sent, but the answer is the same, so it tells nothing. A disabled account is sent one, and entering it fails with `ACCOUNT_DISABLED`.
- **Codes are short-lived, and guesses few.** One works once, for 10 minutes, for at most 5 tries, unless the app [says otherwise](#sign-in-policies). Asking for another does not stop it, so nobody else can void the code you are typing. What bounds guessing is how often codes may be entered for an address or number: 10 times a day from one client address and 30 from all, right or wrong. Sending them counts against the same limit as other mail, 3 in 36 minutes from one address by default.
- **Proof wins.** A code proves that whoever enters it receives at the address or number. When nothing on the account was proven before, someone else may have made it, to sign in as you once you use it. So the first such sign-in removes the account's password, ends its sessions and voids its emailed links, and records `password_removed`. A link that verifies an address has the same rule: on an account with a password it also takes that password, or a browser signed in to the account, and an owner of the address who did not set the password removes it instead. An account that has proven a phone number always asks for the password. For the same reason, an account whose email address is unproven gets no other way in: it cannot add a phone number. An unproven address or number of an account that has a proven one, such as a number copied wrong from another system, does not sign in by code at all.
- **Accounts without a password** can set one with `POST /v1/me:changePassword` and an empty `currentPassword`. Wherever a change to the account asks for the password, they instead need to have signed in within the last 10 minutes, or get `REAUTHENTICATION_REQUIRED`: sign in again with a code and retry.

**Adding a phone number.** In an app that signs in by code, a signed-in user gives an account a number, or moves it to another, by entering the code texted to it:

```sh
curl -s "${me[@]}" "$base/v1/me:changePhone" -d '{"phone":"+8613800138000","password":"…"}'  # {"challengeId":"…",…}
curl -s "${me[@]}" "$base/v1/me:confirmPhoneChange" -d '{"challengeId":"…","code":"042917"}'
```

The account's address is mailed about it, and the number it left is texted, so that a change the owner did not make is noticed. An account with an unverified email address fails with `EMAIL_NOT_VERIFIED`: it verifies the address first.

**Sending texts.** ward talks to no SMS provider. Set `sms.enabled = true`, `sms.url` to an endpoint of yours and `sms.secret` to a `whsec_` secret, and ward posts it each message, signed as [webhooks](#hearing-of-changes) are and retried for as long as the code works:

```json
{"type": "sms.code", "timestamp": "2026-12-14T09:00:00Z",
 "data": {"appId": "…", "appName": "Shop", "to": "+8613800138000", "code": "042917",
  "purpose": "sign_in", "language": "en", "expireTime": "2026-12-14T09:10:00Z"}}
```

Check the signature before sending anything, answer with a 2xx status once the message is accepted, and ignore a `Webhook-Id` you have already handled. `purpose` is `sign_in` or `change_phone`. A message of type `sms.notice`, with the purpose `phone_changed` and no code, tells a number that its account moved to another; word it so.

Texts cost money, and anyone can ask for one, so ward limits them more than mail: 5 at once and 10 an hour from one client address or signed-in user, and 600 an hour for one app, set by `rate_limits.texts`. Send only to countries you serve, and answer the rest with a 2xx status too. Unless `sms.enabled` is set, a call that needs a text fails with `TEXTS_UNAVAILABLE`, and codes reach addresses only.

## Two-factor authentication

A signed-in user adds an authenticator app, such as Google Authenticator or 1Password, to their account. Set `factors.encryption_keys` first; without it, `enrollTotp` fails with `TWO_FACTOR_UNAVAILABLE`.

```sh
curl -s "${me[@]}" "$base/v1/me:enrollTotp" -d '{"password":"…"}'
# {"secret":"JBSWY3DP…","uri":"otpauth://totp/Shop:ada@example.test?issuer=Shop&secret=JBSWY3DP…"}
curl -s "${me[@]}" "$base/v1/me:confirmTotp" -d '{"code":"042917"}'
# {"codes":["k3m9-pq7w-2xhd-6nrt", …]}
```

Show the `uri` as a QR code, and the `secret` for those who type it. Nothing changes until `confirmTotp` takes a code that the app shows; it answers with ten recovery codes, shown that once, and ends the user's other sessions, which were never asked for the factor. Confirm within 10 minutes, or enroll again. An account with an unverified email address fails with `EMAIL_NOT_VERIFIED`, and one with a phone number and nothing verified with `PHONE_NOT_VERIFIED`: whoever made it may not be its owner.

From then on a password or a one-time code is the first factor only. `login` and `signInWithCode` answer with no tokens but a `secondFactor`, which `verifyFactor` finishes with the six digits or a recovery code:

```js
let tokens = await login(identifier, password);
if (tokens.secondFactor) { // { challengeId, methods: ["totp", "recovery_code"], expireTime }
  const res = await fetch(`${ward}/v1/sessions:verifyFactor`, {
    method: "POST", headers, credentials: "include",
    body: JSON.stringify({ challengeId: tokens.secondFactor.challengeId, code }),
  });
  if (!res.ok) throw await res.json();
  tokens = await res.json();
}
```

- **Guesses are few.** A waiting sign-in takes five codes within five minutes, then fails with `SIGN_IN_EXPIRED`, as it does once the password changes, the account is disabled or its sessions are all ended: sign in again. An account takes 20 entries a day from one client address and 30 from all, right or wrong, set by `rate_limits.factors`; changing the password starts the count anew, so that whoever knew the old one cannot keep the owner out. A code of the authenticator works once.
- **The device and the login policy** are those of the first call; the policy applies when the sign-in finishes, and a sign-in it refuses costs no code.
- **It stays on** through a password change or reset, so a mailbox alone does not open the account. One exception: the first one-time code entered for an account on which nothing was ever proven removes it with the password, as [whoever set them](#signing-in-with-codes) may not own the address; an account like that cannot turn it on in the first place.
- **Managing it.** `GET /v1/me/factors` says whether it is on and how many recovery codes are left, `POST /v1/me:regenerateRecoveryCodes` replaces them, and `POST /v1/me:disableTotp` turns it off. The last two, and `enrollTotp`, take the password. Turning it on and off, the operator's reset included, is mailed to the account's address, if it has one.
- **Lost both.** The operator turns it off with `POST /v1/apps/{app_id}/users/{user_id}:resetFactors`, after checking by other means who is asking. It also removes the account's passkeys and disconnects its [providers](#google-apple-and-other-providers), so that nothing another added stays.
- **Shared pools** share the second factor, as they share the password.

## Passkeys

A passkey is a key pair that a user's device keeps for one domain, and uses once it has seen their face, finger or PIN. ward keeps the public half. Signing in with one asks for no identifier, no password and no second factor, and there is nothing to phish: a browser uses a passkey only on its domain.

Name the domain your app's pages are on:

```sh
curl -s "${admin[@]}" -d '{"rpId":"example.com"}' "$base/v1/apps/${app}:setPasskeys"
```

Pages on `https://example.com` and on the app's allowed origins below it may then use passkeys, as may iOS apps associated with the domain. For an Android app, add its origin in `origins`: `android:apk-key-hash:` and the SHA-256 of its signing certificate in unpadded base64url. Web origins named in `origins` replace the ones above, so include `https://example.com` if iOS apps or pages there still need it.

A signed-in user adds one, confirming with their password, and the device's answer goes back as it is:

```js
const post = (path, body) => fetch(`${ward}${path}`, { method: "POST", headers, credentials: "include", body: JSON.stringify(body) })
  .then(async (res) => res.ok ? res.json() : Promise.reject(await res.json()));

// Add a passkey, with the user's access token in headers.
const { challengeId, options } = await post("/v1/me:beginPasskeyRegistration", { password });
const created = await navigator.credentials.create({ publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options) });
await post("/v1/me/passkeys", { challengeId, credential: created.toJSON(), name: "Ada's laptop" });

// Sign in with it, later.
const asked = await post("/v1/sessions:beginPasskey", {});
const used = await navigator.credentials.get({ publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(asked.options) });
const tokens = await post("/v1/sessions:signInWithPasskey", { challengeId: asked.challengeId, credential: used.toJSON() });
```

Android apps hand `options` to Credential Manager as JSON, and send back the JSON it returns. iOS and macOS apps give `ASAuthorizationPlatformPublicKeyCredentialProvider` the `rp.id` or `rpId`, the `challenge` and, to register, the `user.id` and `user.name` of the options, and build `credential` from what it returns, with every value but `type` in unpadded base64url: `{"id", "type": "public-key", "response": {…}}`, where `response` holds `clientDataJSON` and `attestationObject` to register, and `clientDataJSON`, `authenticatorData`, `signature` and `userHandle` to sign in. Both platforms need the domain to name the app, in `/.well-known/apple-app-site-association` or `/.well-known/assetlinks.json`, which you serve yourself.

- **Managing them.** `GET /v1/me/passkeys` lists an account's passkeys, at most 20, with the domain of each and when it last signed in, and `POST /v1/me/passkeys/{passkey_id}:delete` removes one. Adding and removing one are mailed to the account's address, if it has one. An account that may not be its maker's own yet adds none, as with [an authenticator](#two-factor-authentication).
- **They stay** through a password change or reset, and sign in without a second factor, those added before it was turned on too. After recovering an account that another may have used, have its owner look through its passkeys and remove those they do not know: showing the list after a reset, or on turning on two-factor authentication, does that.
- **Keys** are ES256, EdDSA or RS256 of 2048 to 4096 bits.
- **Each challenge** takes one answer within five minutes. What fails says `INVALID_PASSKEY`; ward's log says why, such as an origin that is not one of the app's.
- **The domain** is what a passkey belongs to. Apps that share a pool and a domain take each other's. Passkeys of a domain that you change away from stay, unused until you set it again.
- **Lost devices.** `:resetFactors` removes an account's passkeys, along with its second factor and connected providers.

## Signing in from another device

Someone signed in on one device can sign in another without typing anything there: they scan the code it shows, or, where both are on one computer, confirm in the browser. It is off until the operator turns it on for the app:

```sh
curl -s "${admin[@]}" -d '{"enabled":true}' "$base/v1/apps/${app}:setDeviceLogin"
```

The device that signs in begins, describing itself as in [any other sign-in](#devices-and-push), and gets two values:

```js
const { code, secret, expireTime } = await post("/v1/sessions:beginDeviceLogin", { method: "scan", device });
showQR(`https://app.example.com/device#${code}`);  // the code, and nothing else, leaves this device
const { state, displayName, number } = await post("/v1/sessions:getDeviceLogin", { secret });  // every few seconds
if (state === "approved") tokens = await post("/v1/sessions:signInWithDevice", { secret });
```

The device that is signed in takes the code, shows its user who asks, and answers with their choice:

```js
const { method, device, sameNetwork, numbers } = await post("/v1/me:claimDeviceLogin", { code });
await post("/v1/me:approveDeviceLogin", { code, number });  // or /v1/me:refuseDeviceLogin
```

- **The code is not enough.** It names the sign-in to whoever approves it; only the `secret`, which the waiting device keeps to itself, collects the session, once. Both are 256 random bits, kept as hashes. Put the code in the fragment of a link, which browsers send to no server and no `Referer`, and drop it from the address once read. The tokens go to the device that signs in, a browser's refresh token into its cookie as ever; the approving device never sees them.
- **`scan` asks for a number.** Once the code is claimed, the waiting device gets a `number` of two digits to show, and the approving one three `numbers` to choose from. A wrong choice refuses the sign-in and answers `DEVICE_LOGIN_MISMATCH`. Someone who was only sent a stranger's code has no screen to read the number from.
- **`browser` asks for the way back.** `:approveDeviceLogin` answers with a `completion`, which the page hands to the app on the same computer by a link that only that app opens, such as `shop://device/done#…`; `:signInWithDevice` wants it beside the secret. A stranger whose link was approved elsewhere never gets it. Don't pass it through a server.
- **Say what is asked.** Show the device's name and platform, both of its own telling, and `sameNetwork`, which says whether the two have the same address, and is often false for a phone on mobile data. Tell the user to go on only if they started this themselves. The waiting device shows `displayName`, so that nobody ends up in someone else's account unawares.
- **States** are `waiting`, `claimed`, `approved`, `signed_in`, `refused` and `cancelled`. The first user to claim a code keeps it, and `:claimDeviceLogin` answers them again with the present state. `:cancelDeviceLogin` lets the waiting device give up. A sign-in must be approved within three minutes, or [what the app sets](#sign-in-policies), and collected within one more; ask for a new code before that. Anything unknown, expired, used or someone else's is `INVALID_DEVICE_LOGIN`.
- **Who may approve:** a user, with an open session of the same app that is still open when the new one is collected. Machines, secret keys and operators cannot. The account must still be allowed to sign in.
- **The new session** is one like any other, under the app's [login policy](#devices-and-push), and ended with the others by signing out everywhere. No second factor is asked, as the approving session passed it; but the new one counts as signed in when the approving one was, not now, so it opens nothing that wants a recent sign-in. The account's [security events](#signed-in-users) show `sign_in_approved` or `sign_in_refused` with the address of the approving device, and `signed_in` with that of the new one.

## Using ward from an app

An app takes three things from ward: it signs users in, verifies the access tokens of its requests, and hears of changes to its users.

| To | With |
|---|---|
| Sign users in | [ward's login page](#signing-in-at-ward), with any OpenID Connect library, or screens of its own that call the API [from the browser](#calling-ward-from-a-browser) or [its backend](#calling-ward-from-a-backend). |
| Verify requests | [ward's public keys](#verifying-access-tokens), with any JWT library. |
| Hear of users and sessions | [Webhooks](#hearing-of-changes), signed as Standard Webhooks describes. |

A backend in Go uses [`sdk`](https://pkg.go.dev/github.com/luminyra/ward/sdk/go), a module of its own that needs none of ward's server:

```sh
go get github.com/luminyra/ward/sdk/go
```

Its package is `ward`: `import ward "github.com/luminyra/ward/sdk/go"`. It verifies the tokens of one app or several (`ward.NewVerifier`) and the identity headers of a gateway, checks [roles](#organizations-and-roles), receives events by webhook (`ward.Webhook`) or from NATS (`ward.NewConsumer`), and calls the API over gRPC for each app it holds a key of (`ward.Dial`). The event types alone are in `github.com/luminyra/ward/event`, a module that depends on dove/envelope alone. Other languages generate their clients from [`api/proto`](api/proto).

## Signing in at ward

Instead of building sign-in screens, an app may send its users to ward's login page. ward is then its OpenID Provider and the app an OpenID Connect client, whose `client_id` is the app ID. Say where ward may send them back:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setRedirectURIs" \
  -d '{"redirectUris":["http://localhost:3000/callback"],"postLogoutRedirectUris":["http://localhost:3000/"]}'
```

Then give any OpenID Connect library the `issuer`, the `client_id` and one of the redirect URIs; it finds the rest at `/.well-known/openid-configuration`. ward takes the authorization code flow with PKCE (`S256`) and no other. An app that can keep a secret may authenticate at the token endpoint with a [secret key](#calling-ward-from-a-backend) as its `client_secret`, by `client_secret_basic` or `client_secret_post`; a browser or native app has none, and a browser app's origin must be one of the app's allowed origins.

| Endpoint | Purpose |
|---|---|
| `GET /oauth2/authorize` | Send the browser here with `response_type=code`, `client_id`, `redirect_uri`, `code_challenge`, `code_challenge_method=S256`, `scope`, `state` and `nonce`. ward also honours `prompt` (`none`, `login`), `max_age`, `login_hint`, `id_token_hint`, `ui_locales` and `ui_theme`, and `provider`, which sends a browser that is not signed on straight to that [provider](#google-apple-and-other-providers) of the app, for apps with sign-in screens of their own. |
| `POST /oauth2/token` | Trade the `code`, once and within a minute, or a `refresh_token`. |
| `GET /oauth2/userinfo` | The account of an access token. |
| `POST /oauth2/revoke` | Sign out the app's session of a refresh token. |
| `GET /oauth2/apps`, `GET /oauth2/apps/{app_id}/icon/{digest}/{size}.png` | The [names and icons of apps](#names-and-icons-of-apps), for anyone. |
| `GET /oauth2/logout` | Sign the browser out of ward, with `id_token_hint` or `client_id`, and optionally `post_logout_redirect_uri` and `state`. |

- **The page** shows the app's [icon and name](#names-and-icons-of-apps), and offers what the app takes: a password, a [code](#signing-in-with-codes), which also signs up a new address or number that the app signs up, and a [passkey](#passkeys) when ward's own domain is the app's `rp_id` or below it. It asks for the second factor of accounts that have one. It names the host the user goes back to.
- **Language and scheme.** The page is in the browser's language and follows its light or dark scheme until the user picks otherwise in the corner of the page; a cookie on ward remembers that for a year, on every page of ward's and for every app, and the request, what was typed and any error stay as they were. With [`look_domain`](#configuration), Deck shares the pick, before that cookie. An app may set either for a request, before both cookies: `ui_locales` names languages in order of preference, such as `zh-CN en`, and `ui_theme` is `light`, `dark` or `system`. An app that sends `ui_theme`, even empty, gets what was picked back with the `code`, as `ui_locales` and `ui_theme`, so that it can go on in the same look. Values ward does not have are ignored, as are `ui_locales` of more than 256 bytes. Any registered app may learn the two picks in this way, also with `prompt=none`.
- **Accounts.** For an app that takes passwords, the page links to one that asks for a reset link and, when the app signs up email addresses or usernames, to one that signs up. A new username signs straight in; a new address is told to read its mail, which says the same whether or not the address had an account. Where the app has set no [email link](#how-it-works) of its own, the verification, reset and new-address emails open ward's pages, whose work waits for a button, so that a mail scanner opening the link uses nothing up.
- **Single sign-on.** Signing in leaves a cookie on ward for the pool. While it lasts, every app of the pool that asks gets its code at once, without the page. It lasts as the sessions do of the app that it was signed in through, by default `tokens.refresh_ttl` after its last use, up to `tokens.session_ttl`; the apps' own sessions may go on after it. `prompt=login` or `max_age` ask for the sign-in again, and `prompt=none` for none, answering `login_required` if there is no sign-on.
- **Sessions.** Each code gives the app a session of its own, like any other: listed, revocable, and told of by `session.ended`. Its access token is the same as from the API, and works at `/v1/me`. No device is named, so of the app's [login policy](#devices-and-push) only `max_sessions` applies.
- **Refreshing** takes the `client_id` and the refresh token; a session whose code was traded with a secret key takes the key again, at the token endpoint or at `sessions:refresh`, and fails with `CLIENT_AUTHENTICATION_REQUIRED` without it. Tokens rotate, and reuse ends the session.
- **Limits.** Token, revocation and userinfo requests use the per-address lookup limit before authentication. A valid secret exempts the request from the additional end-user limit. A fresh cached secret matching the app also skips the lookup limit because it needs no database query. Pages count against the end-user address.
- **Signing out.** Revoking or `sessions:logout` ends one app's session and keeps the browser signed on, so its next request is granted without asking. `/oauth2/logout` ends the sign-on and every session started from it, in every app, which hear of it by webhook; the same user signing in again in the browser keeps the earlier sessions in that group, and another user signing in there signs them out. With an unexpired `id_token_hint`, the sessions that came with that ID token end even after the sign-on has lapsed. ward asks the user first unless the app sends the ID token of the signed-in user. An expired ID token with a valid signature identifies only the app by its audience. The browser must confirm before logout. Its subject and session ID are ignored. Invalid signatures are rejected. A password change or reset, a disabled account or revoking the sign-on among the user's sessions end it too.
- **Tokens.** The ID token is for the app to read. It has `sub`, `sid`, `nonce`, `auth_time`, the user's `roles` in the app and, as the scopes `email`, `profile` and `phone` ask, the user's identifiers, name and [picture](#accounts), the last as a URL or not at all. It is signed with keys of its own, derived from `tokens.signing_keys` and published at `/oauth2/jwks.json` with those of access tokens, so that it never passes for an access token at ward or with the keys of `/.well-known/jwks.json`. The scopes do not limit the access token or `userinfo`, which answer as `/v1/me` does, but for the picture, which is a URL in `userinfo` too: register only apps you trust with their users' accounts.

### Google, Apple and other providers

The login page can also sign users in with other OpenID Providers, at most 8 for an app. Register a client with the provider, with `<issuer>/oauth2/callback`, of ward's issuer, as its redirect URI, and tell ward:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setIdentityProvider" -d '{
  "provider": {"id": "google", "name": "Google", "issuer": "https://accounts.google.com", "clientId": "…"},
  "clientSecret": "…"
}'
```

Sign in with Apple takes a secret that ward signs itself, so give the key Apple made in place of one:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setIdentityProvider" -d '{
  "provider": {"id": "apple", "name": "Apple", "issuer": "https://appleid.apple.com", "clientId": "com.example.web"},
  "teamId": "…", "keyId": "…", "privateKey": "-----BEGIN PRIVATE KEY-----\n…"
}'
```

Setting a provider again with the same `id` replaces it, and `:removeIdentityProvider` with a `providerId` takes it away, keeping what users connected for when it is set again. ward reaches each provider over HTTPS, finds its endpoints and keys through discovery, and keeps its secret or key as it is, since it must use it. Of the providers that speak no OpenID Connect, ward knows [WeChat](#wechat); others, such as GitHub, are not supported.

- **Who signs in.** ward knows a person by the provider's issuer and subject, within a pool. It asks a user with [two-factor authentication](#two-factor-authentication) for the code, as after a password.
- **New users** get an account with their verified email address and name, without a password, in an app that signs up email addresses. A provider whose ID tokens do not say `email_verified` makes none.
- **Their picture** is taken too where the provider has `"takePicture": true`, which is off by default: the `https` URL that the provider tells, WeChat's included, as the account's [`picture`](#accounts). Like the name, it is taken once, when the account is made: an account that exists keeps what it has, a cleared picture stays cleared, and connecting a provider changes nothing. The URL is the provider's, and may stop working when the person changes their picture there; copy the file if you mean to keep it.
- **An address with an account** is not joined to it on the provider's word. The page asks the user to sign in to it as before, once, then asks whether to connect, naming both. It asks the same when the provider vouches for no address, or the app signs up none. Nothing is connected without that yes.
- **Connecting from settings.** Send a signed-in user to the authorization endpoint with `link=google`, and ward asks whether to connect, then returns them to the app. It asks for a sign-in first if theirs is more than 10 minutes old, and makes no account on the way, by code or with a provider. Any of the app's ways to sign in serves, the one being connected included for those who have it already. With an `id_token_hint`, only the account it names is asked. The redirect back does not say what the user chose: list the account's connections to see.
- **At the provider**, ward asks it to have the user pick an account (`prompt=select_account`), and when connecting to sign them in again (`prompt=login`) if its discovery document lists that. Most providers do not say, and may answer from the session their user has there, so the 10 minutes above are about ward's sign-in, not theirs.
- **Accounts that may not be their maker's** connect nothing, as with [an authenticator](#two-factor-authentication): an unverified address must be verified first.
- **Managing them.** `GET /v1/me/identities` lists what is connected, at most 10, with a WeChat user's `unionId` and `openIds`, and `POST /v1/me/identities/{identity_id}:delete` disconnects one. The app's backend reads the same of any of its users at `GET /v1/users/{user_id}/identities`. Both changes are mailed to the account's address, if it has one. Like passkeys, connections stay through a password change or reset. An account that another may have used is cleared of them by the operator's [`:resetFactors`](#two-factor-authentication).

### WeChat

WeChat signs people in with OAuth 2.0 of its own, not OpenID Connect, so ward speaks it apart. A WeChat provider names up to two WeChat apps of yours:

- a **website app** (网站应用) of the [WeChat Open Platform](https://open.weixin.qq.com), whose QR code the login page sends computers to (`snsapi_login`): the user scans it with WeChat on their phone;
- an **Official Account** (公众号), whose web authorization signs in those who open the login page inside WeChat's own browser (`snsapi_userinfo`, or `snsapi_base`).

Give either, or both, with the AppSecret of each. Register ward's host, as `issuer` names it, as the website app's authorization callback domain and as the Official Account's web authorization domain:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setIdentityProvider" -d '{
  "provider": {"id": "wechat", "name": "微信", "kind": "wechat",
    "wechat": {"openAppId": "wx0123456789abcdef", "mpAppId": "wxfedcba9876543210", "mpScope": "snsapi_userinfo", "signUp": true}},
  "wechatOpenSecret": "…", "wechatMpSecret": "…"
}'
```

- **Which app.** The login page tells WeChat's browser by the `MicroMessenger` in its User-Agent: there it uses the Official Account, elsewhere the website app's QR code. A provider offers itself only where one of its apps works, so one with an Official Account alone shows inside WeChat only.
- **Who signs in.** WeChat names a person by an openid of each app, and, for the apps of one Open Platform account, by one unionid. ward keeps a WeChat user by their unionid, so that the QR code and WeChat's browser sign in to the same account, or by their openid in the app where WeChat gives none. Bind both apps to one Open Platform account: a provider with both apps refuses a sign-in that comes without a unionid, with `IDENTITY_REFUSED`, rather than make two accounts of one person. One kept by an openid takes its unionid when WeChat first gives it. The issuer of every WeChat identity is `https://open.weixin.qq.com`.
- **`mpScope`.** `snsapi_userinfo`, the default, shows WeChat's consent page and gives the nickname and unionid; `snsapi_base` asks nothing, and gives the unionid only of a user who authorized the account before or follows it, so use it with an Official Account alone.
- **New users.** WeChat vouches for no address, so ward makes no account unasked. The page says that the WeChat account is not connected yet and asks the user to sign in to theirs once to connect it, as for any provider. With `signUp`, it also offers **Create a new account with WeChat**, which makes an account without an address or password, with a made-up username (`wx_` and twelve letters and digits, or as the [username policy](#accounts) says) and the WeChat nickname as its name; the user may add an address or a password later. A request that connects a provider never offers it.
- **Connecting.** A signed-in user connects WeChat from the app's settings with `link=wechat`, as any provider. A WeChat already connected to another account answers `IDENTITY_TAKEN`.
- **The openid, for WeChat Pay.** JSAPI payments need the payer's openid in the WeChat app that pays. ward keeps a WeChat user's openid of each app they signed in with, or that the operator [imported](#moving-users-in), and the app's backend reads them with its secret key: `GET /v1/users/{user_id}/identities` answers `{"identities": [{"provider": "wechat", "unionId": "…", "openIds": {"wxfedcba9876543210": "o…"}, …}]}`. In Go, `App.WeChatOpenID(ctx, userID, appID)`. The tokens carry none of it: an openid is for the backend that charges, not for every API the token reaches.
- **Failures.** WeChat's `errcode` answers are logged with the code. One that WeChat is busy with (`-1`, or over its limits) shows as `IDENTITY_PROVIDER_UNAVAILABLE`, as does WeChat not answering within `wechat.timeout`; any other, such as a code used twice or a wrong AppSecret, as `IDENTITY_REFUSED`. The AppSecrets are never logged.
- **Testing.** `cmd/wechat-fake` is a fake of WeChat's sign-in for development and tests, which asks for a user name in place of a scan and derives each user's openids and unionid from it. Point `wechat.open_url` and `wechat.api_url` at it, never in production:

  ```sh
  go run ./cmd/wechat-fake -addr :12113 -app wx0123456789abcdef:open-secret:acme -app wxfedcba9876543210:mp-secret:acme
  ```

  Go tests use the same fake in process, from `internal/adapter/wechat/wechattest`.

### MCP clients

An MCP server, such as Deck's at `/mcp`, can take the access tokens of an app and name ward as its authorization server. Claude Code and other MCP clients then sign a user in with nothing set up by hand, as the [MCP authorization specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization) describes. Name the server in ward's configuration; without one, all of this is off:

```toml
[mcp]
redirect_uris = []                     # https ones of clients on the web, each exactly

[[mcp.resources]]
url = "https://deck.example.com/mcp"   # as the server's own metadata has it
app = ""                               # whose tokens it takes; empty is the console's app
```

The server publishes its protected resource metadata ([RFC 9728](https://www.rfc-editor.org/rfc/rfc9728)) with `resource` as that `url` and ward's `issuer`, letter for letter, in `authorization_servers`. Clients do the rest:

| Endpoint | Purpose |
|---|---|
| `GET /.well-known/oauth-authorization-server` | ward's metadata ([RFC 8414](https://www.rfc-editor.org/rfc/rfc8414)), the same as the OpenID one, with the `registration_endpoint` in both. For an issuer with a path, that path follows. |
| `POST /oauth2/register` | Registers a client ([RFC 7591](https://www.rfc-editor.org/rfc/rfc7591)), without a token: JSON with `redirect_uris` and optionally `client_name`. Answers 201 with a `client_id` that starts with `mcp_`, and never a secret. |
| `GET /oauth2/authorize` | As for an app, with the registered `client_id`, and with `resource` ([RFC 8707](https://www.rfc-editor.org/rfc/rfc8707)), one of the configured ones, or the answer is `invalid_target`. |
| `POST /oauth2/token`, `POST /oauth2/revoke` | As for an app, with the `client_id` alone. `resource` may be left out, and otherwise must be the one granted. |

- **Redirect URIs** are `http` on `localhost`, `127.0.0.1` or `[::1]`, whose port may differ from the one registered, or an entry of `mcp.redirect_uris`, exactly. ward registers those that are, and refuses with `invalid_redirect_uri` a client that has none.
- **The user is asked every time,** signed on or not, on a page that shows the client's name, which is only what it calls itself, the host it goes back to, the app and the account. No other site can frame the page or answer for the user, and `prompt=none` gets `consent_required`.
- **The organization** that the client works for is picked on the same page, by a user who is in any: its tokens carry `org_id` and `org_roles` as after a [switch](#organizations-and-roles), for as long as the user is a member. The client cannot change it; signing it in again can.
- **The access token** is like any other of the app: `aud` is the app ID, and the user's roles hold as everywhere, so whoever allows a client lets it do all they can do. There is no ID token.
- **Its session** is its own. It is listed under the client's name as the device's, and its user ends it as any other; so do a password change, a disabled account, and a reused code or refresh token. Signing the browser out leaves it open. Of the app's [login policy](#devices-and-push), `max_sessions` counts these sessions apart from the app's own, so that neither signs the other out.
- **Codes and refresh tokens** work for the client they were given to, with its resource, and for no app or other client, nor at `sessions:refresh`. Taking a resource out of the configuration stops its refresh tokens at the next start.
- **Registrations** count against `rate_limits.client_registrations`. One that nobody allowed anything goes after a week, and the oldest of those as soon as there are more than 10,000; any other 180 days after the last time, once it has no open session. A client whose registration is gone gets `invalid_client`, and registers again.

ward does not read client ID metadata documents; clients that prefer them register instead.

## Calling ward from a browser

Send the app ID in the `X-Ward-App` header and include credentials, so the browser stores and sends the session cookie:

```js
const ward = "https://auth.example.com";
const headers = { "Content-Type": "application/json", "X-Ward-App": APP_ID };

async function login(identifier, password) { // an email address, username or phone number
  const res = await fetch(`${ward}/v1/sessions:login`, {
    method: "POST", headers, credentials: "include",
    body: JSON.stringify({ identifier, password }),
  });
  if (!res.ok) throw await res.json();
  return res.json(); // { accessToken, accessTokenExpireTime, refreshTokenExpireTime }
}

async function refresh() {
  const res = await fetch(`${ward}/v1/sessions:refresh`, { method: "POST", headers, credentials: "include" });
  return res.ok ? res.json() : null; // null: sign in again
}
```

Signing in with a [code](#signing-in-with-codes) sets the same cookie. Refresh shortly before `accessTokenExpireTime`. A replaced refresh token still works for `tokens.refresh_reuse_grace`, 10 seconds by default, so a retry after a lost response, or two tabs refreshing with the same cookie, keep the session; a replaced token used later ends it. Sign out with `POST /v1/sessions:logout`, which also clears the cookie.

The cookie is named `__Host-ward_rt_<app ID>` and is `Secure`, `HttpOnly` and `SameSite=Strict`. Browsers accept it only over HTTPS, except on `localhost`.

## Calling ward from a backend

Issue a secret key for the app and keep it in the backend's secret store:

```sh
curl -s "${admin[@]}" -d '{}' "$base/v1/apps/${app}/secretKeys"  # {"secretKey":{...},"secret":"sk_..."}
```

**Give a service that only looks users up a key that only reads.** It is made with `{"readOnly":true}`, or in the console, begins with `rk_`, and stays what it is: no key is made more or less later.

```sh
curl -s "${admin[@]}" -d '{"readOnly":true}' "$base/v1/apps/${app}/secretKeys"  # {"secretKey":{…,"readOnly":true},"secret":"rk_..."}
```

- **What it may call** is a list in ward, which a new method is not on: `GetUser`, `ListUserIdentities`, `ListPushTargets`, `GetAccess`, `ListUsersWithRoles`, `ListOrganizations`, `GetOrganization`, `ListMembers`, `GetMachine` and `GetCallingKey`. Everything else, public methods such as signing in included, answers 403 with `READ_ONLY_KEY`. The OAuth endpoints do not know it: it trades no code or refresh token and ends no session.
- **What it does not see.** Push targets come without the `sessionId`, and machines without their public keys.
- **What it still sees** are users' addresses, phone numbers, identities and push tokens, which are what such a service is for. Keep it as secret as a full key.
- **Who made it.** `GET /v1/apps/{app_id}/events` lists `secret_key_created`, `read_only_key_created` and `secret_key_revoked`, with how the key ends, `keyHint`, who did it, and from where, for `events.retention`.
- **Which one is it?** `GET /v1/access/key` tells the holder of a key the app and whether it only reads, so that a service can refuse a full one.

It suits bell, which finds people's addresses and devices, and the [`leavers`](sdk/go/README.md#users-deleted-unheard) commands of other services. A service that also tells ward of push tokens that no longer work, with `UnregisterPushToken`, needs a full key for that; without it, a dead token stays until its session ends.

Send a key as a bearer token, and pass the end user's address in `X-Ward-Client-IP` so that ward applies end-user limits separately. Before it trusts the forwarded address, ward counts credential lookups against the backend address. Pass their User-Agent in `X-Ward-Client-User-Agent`, for their list of sessions and security events. ward believes those headers only from callers with a full secret key.

```sh
curl -s -H "Authorization: Bearer $secret" -H "X-Ward-Client-IP: 203.0.113.7" -H 'Content-Type: application/json' \
  "$base/v1/sessions:login" -d '{"identifier":"ada@example.test","password":"correct horse battery"}'
```

Over gRPC, send the same values as `authorization` and `x-ward-client-ip` metadata. Backends get the refresh token in the response body and send it back in the `refreshToken` field of Refresh and Logout.

In Go, `ward.Dial` returns a client over one connection that holds the secret keys of one app or several, by app ID; `client.App(id)` returns the clients that send that app's key with every call. A service that serves many apps, such as a gateway, dials once. `ward` serves gRPC without TLS, so connect to the TLS of your reverse proxy, or set `Insecure` inside a private network:

```go
client, err := ward.Dial(ward.ClientConfig{
    Address:    "ward.internal:9090",
    SecretKeys: map[string]string{shopID: shopKey, blogID: blogKey},
    Insecure:   true,
})
if err != nil {
    return err
}
defer client.Close()

shop, err := client.App(shopID) // ward.ErrUnknownApp without its key
// The end user's address and User-Agent, from the request being served.
ctx = ward.ForEndUser(ctx, ip, userAgent)
tokens, err := shop.Sessions.Login(ctx, &sessionv1.LoginRequest{Identifier: identifier, Password: password})
// What a user does with their own account takes their token.
profile, err := shop.Accounts.GetProfile(ward.AsUser(ctx, accessToken), &accountv1.GetProfileRequest{})
// Where to push to a user, and dropping a token the provider refused.
targets, err := client.PushTargets(ctx, shopID, userID)
err = client.UnregisterPushToken(ctx, shopID, "apns", token)
```

`Sessions`, `Users`, `Access` and `Accounts` are the generated clients of the services of those names, from `github.com/luminyra/ward/api`. `PushTargets` returns the [push targets](#devices-and-push) of a user, none for an unknown one, each with its session, provider, token, environment and device.

## Devices and push

A native client, or the backend that signs it in, describes its device in the login request. Every field is optional, so browsers that send none sign in as before:

```json
{
  "identifier": "ada@example.test",
  "password": "correct horse battery",
  "device": {"deviceId": "6f1c2a9e-…", "platform": "ios", "name": "Ada's iPhone", "model": "iPhone16,2", "appVersion": "1.4.0"}
}
```

`deviceId` is an ID the client generates once per installation and keeps, at most 128 characters without spaces. `platform` is `ios`, `android`, `macos`, `windows`, `web` or `other`. `name` and `model` take up to 100 characters, and `appVersion` up to 50. The session keeps the device: the user's list of sessions shows it, access tokens carry `device_id` and `platform`, and `session.ended` webhooks carry all of it.

**Login policy.** A sign-in with the `deviceId` of an open session always ends that session, as `replaced`: the device is signing in again, say after the app lost its tokens. Beyond that, the operator sets, per app, what a sign-in does on a platform where the user already has open sessions, and how many sessions a user may have open:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setLoginPolicy" \
  -d '{"platformRules":[{"platform":"ios","conflict":"replace"},{"platform":"windows","conflict":"reject"}],"maxSessions":5}'
```

| Conflict | A sign-in on a platform where the user has other open sessions |
|---|---|
| `allow` | Keeps them. The default for every platform without a rule. |
| `replace` | Ends them, as `replaced`. |
| `reject` | Fails with 409 `ALREADY_SIGNED_IN`, and is recorded as the security event `sign_in_rejected`. The user signs the other device out first, from it or with Revoke. A user who lost that device, or reinstalled the app under a new `deviceId`, and has no other to revoke it from, resets their password, or waits for the session to expire. An account without a password has only the last way, or the operator, so prefer `replace` where users sign in by code. |

The rules apply in that order: same device, then the platform's rule, then `maxSessions`, which, when the sessions left and the new one exceed it, ends the least recently used as `session_limit`. A sign-in or a session that names no platform has no platform rule but counts against the limit. The policy is checked only after the password matched, so a refusal tells nothing to someone without it. Each call replaces the whole policy; `maxSessions` is at most 1000, and `0` means no limit. Changes apply to later sign-ins and end no session by themselves.

**Push tokens.** A signed-in client registers where push notifications reach it, for the session of its access token:

```sh
curl -s -H "Authorization: Bearer $access_token" -H "X-Ward-App: $app" -H 'Content-Type: application/json' \
  "$base/v1/me:setPushToken" -d '{"provider":"apns","token":"00fc13ad…","environment":"production"}'
```

`provider` is `apns`, `apns_voip` (the PushKit token), `fcm` or `wns`, and `environment`, `sandbox` or `production`, is required for the two APNs providers and refused for the others. A session holds one token of each provider, so that an iPhone that takes calls registers both of its own. An empty `token` clears the provider's, and `{}` clears them all. A token belongs to one session at a time: registering it moves it from any other session of the app, as when another user signs in on the device. Ending a session drops its tokens.

The app's backend reads a user's tokens with its secret key, and passes them to a sender such as [beam](https://github.com/luminyra/beam), which names its providers as the backend registers them. Each entry is one token, so a session with two providers has two, with the same `sessionId`. When the provider reports a token as no longer valid, which beam calls `Unregistered`, the backend tells ward, which clears it from whichever session holds it:

```sh
curl -s -H "Authorization: Bearer $secret" "$base/v1/users/${user_id}/pushTargets"
# {"pushTargets":[{"sessionId":"…","device":{…},"provider":"apns","token":"00fc13ad…","environment":"production","updateTime":"…"}]}
curl -s -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' \
  "$base/v1/users:unregisterPushToken" -d '{"provider":"apns","token":"00fc13ad…"}'
```

A backend that caches what it read drops it on the [`session.push_tokens_changed`](#hearing-of-changes) webhook, which follows every change to the tokens of an open session, and on `session.ended`.

Only open sessions are listed, oldest first. Send an APNs token to the environment it names: a token sent to the other one comes back `Unregistered`.

## Signed-in users

A user manages their own account with their access token, sent to the `/v1/me` methods as `Authorization: Bearer <access token>`. A browser adds it to the headers it already sends:

```js
const res = await fetch(`${ward}/v1/me`, {
  headers: { ...headers, Authorization: `Bearer ${accessToken}` }, credentials: "include",
});
```

Unlike your API, which verifies a token on its own, ward also checks that the token's session is still open and the account enabled. Signing out, a password reset or disabling the account therefore takes effect here at once. Send the token only to `/v1/me`: every other method rejects an expired one, except the browser's calls to `/v1/sessions:*`, which ignore it.

- **Update profile** sets the display name and the [picture](#accounts).
- **Set username** takes the password. A username another account of the pool has is refused with `USERNAME_TAKEN`. The app may limit [how often it changes and to what](#accounts). An [account without a password](#signing-in-with-codes) confirms this and the changes below by having signed in lately instead.
- **Change phone** takes the password and texts a code to the new number, which `POST /v1/me:confirmPhoneChange` takes.
- **Change password** takes the current one. It ends every other session, voids emailed links and mails a notice.
- **Change email** takes the password and mails a link to the new address, and a notice to the current one if there is one; it is also how an account without an address gets its first. Nothing changes until the user who asked confirms it: your page posts the link's token to `POST /v1/me:confirmEmailChange` where the user is signed in, or to `POST /v1/users:confirmEmailChange` with the account's password, which works on any device. ward's page takes the password too, or a browser that is signed in to the account. An account without a password needs to be signed in there. A new request cancels the link of an earlier one. Asking for an address that already has an account is answered the same way, and its owner is told instead.
- **Delete account** takes the password and removes the user and their sessions for good.
- **Sessions** are listed with when they started, were last used and expire, the address and User-Agent they were last used from, the device they run on, the providers of their push tokens, and which one is asking. A browser's sign-on [at ward](#signing-in-at-ward) is one too, marked `singleSignOn`, and revoking it ends the sessions started from it. Revoking one, or all, stops their refresh tokens at once; access tokens already issued stay valid at your API until they expire, unless it [hears of the end](#hearing-of-changes).

A wrong password on any of these counts against the same per-account limit as a failed sign-in.

**Security events.** `GET /v1/me/events` lists what happened to the account, newest first, with the time, address and User-Agent: `registered`, `email_verified`, `signed_in`, `sign_in_approved`, `sign_in_refused`, `sign_in_failed`, `sign_in_rejected`, `signed_out`, `token_reused`, `password_rejected`, `password_changed`, `password_reset`, `email_change_requested`, `email_changed`, `username_changed`, `phone_changed`, `password_removed`, `session_revoked`, `sessions_revoked`, `totp_enabled`, `totp_disabled`, `recovery_codes_regenerated`, `recovery_code_used`, `factor_rejected`, `passkey_added`, `passkey_removed`, `identity_linked`, `identity_removed`, `factors_reset`, `created`, `disabled` and `enabled`. The last four are the operator's doing and carry no address or User-Agent. The operator reads the same list at `GET /v1/apps/{app_id}/users/{user_id}/events`. Events are kept for `events.retention`, 90 days by default, and go with the account.

The address and User-Agent are what was reported, and are not proof of anything. For a backend that calls with its secret key they come from `X-Ward-Client-IP` and `X-Ward-Client-User-Agent`; send both. A backend that calls `/v1/me` with a user's access token is recorded as itself: ward ignores those headers there.

Key your own data by the user ID, which never changes. To keep a copy of addresses, names or pictures current, or to clean up after a deleted account, [take webhooks](#hearing-of-changes).

## Organizations and roles

ward says who a user is; your app decides what they may do. To help it decide, ward keeps two kinds of roles and puts them in access tokens. A role is a word your app chooses, of lowercase letters, digits and `_.:-`, such as `admin` or `billing:read`, at most 20 of them for a user in one place.

- **Roles in an app** belong to the app alone.
- **Organizations**, such as the customers of a business app, group the users of a pool, so apps that share a pool share them. A member has roles in each.

Your backend decides who has what, with its [secret key](#calling-ward-from-a-backend):

```sh
backend=(-H "Authorization: Bearer ${secret}" -H 'Content-Type: application/json')

curl -s "${backend[@]}" "$base/v1/users/${user}:setRoles" -d '{"roles":["editor"]}'
curl -s "${backend[@]}" "$base/v1/organizations" -d '{"name":"Acme"}'
# {"organizationId":"…","name":"Acme","createTime":"…"}
curl -s "${backend[@]}" "$base/v1/organizations/${org}/members/${user}:set" -d '{"roles":["owner"]}'
```

To find who holds a role in the app, such as whom to tell of something that waits for an administrator, ask for the roles, any of which will do. Only users who may sign in are listed:

```sh
curl -s "${backend[@]}" "$base/v1/access/users?roles=admin&roles=support"
# {"users":[{"userId":"…","roles":["admin"]}],"nextPageToken":""}
```

A token speaks for one organization at a time. A signed-in user reads theirs from `GET /v1/me/organizations`, and the client switches by refreshing with the one it wants:

```sh
curl -s "${backend[@]}" "$base/v1/sessions:refresh" \
  -d '{"refreshToken":"…","organizationId":"…"}'
```

The new access token and those after it carry `org_id` and `org_roles`; an empty `organizationId` leaves the organization. Asking for one the user is not in fails with `NOT_A_MEMBER` and keeps the refresh token good. At ward's token endpoint the parameter of a `refresh_token` grant is `organization`. Changes of roles and members show from the next refresh, so at most `tokens.access_ttl` later.

Who may invite or remove members is for your app to decide: its backend checks the caller's roles, then calls ward.

In Go, [`sdk`](#using-ward-from-an-app) guards with the roles, inside the middleware that [verifies the token](#verifying-access-tokens):

```go
mux.Handle("POST /articles", ward.RequireRole("editor", "admin")(createArticle)) // any of them

org := func(r *http.Request) string { return r.PathValue("org") }
mux.Handle("POST /orgs/{org}/invitations", ward.RequireOrganizationRole(org, "owner")(invite))

handler := verifier.HTTP(mux)
```

A gRPC or trans service declares roles on its methods, as scopes that start with `role:`, and passes `mw.Authorize(ward.Authorize)` in place of `mw.Authorize(seal.RequireScopes)`:

```proto
rpc DeleteArticle(DeleteArticleRequest) returns (DeleteArticleResponse) {
  option (trans.v1.access) = {scopes: ["role:editor"]};
}
```

Where only the data tells which organization owns it, load it and then ask `who.HasOrganizationRole(order.OrgID, "owner")`, which is false for a session that speaks for another organization.

## Machines

A machine is a principal of an app that is not a person: an AI agent, a bot, a job executor, a connector installed on someone's laptop. It calls the app's services as itself, with access tokens of its own, and no one signs in for it. It belongs to one app, may act in one organization, and is owned by one of the app's users or, when no owner is named, by the app's backend. The backend gives it a display name, a `kind` of the app's choosing (`agent`, `bot`, `executor`…), roles in the app and in its organization, and the OAuth scopes it may ask for.

**IDs.** A machine's ID is `machine_` and a UUIDv7, such as `machine_0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f`, where a user's is a bare UUID. It is the `sub` of the machine's tokens, so a service tells a machine from a user by the subject alone, also behind a gateway whose `Identity-*` headers carry nothing else: `ward.IsMachineID(sub)`, `Identity.IsMachine()` or `event.IsMachine(id)`.

**Keys.** A machine signs in with a private key that never leaves it; ward keeps the public half, as a PEM `PUBLIC KEY` or a JWK, of a P-256, Ed25519 or RSA (2048 to 4096 bits) key. It may have up to 10, each with an optional expiry, so a key is rotated by adding the new one and deleting the old. A key's ID is its [RFC 7638](https://www.rfc-editor.org/rfc/rfc7638) JWK thumbprint, which the machine works out by itself. The backend registers a key the machine made, or gives the machine a one-time **enrollment code** (`enroll_…`, lasting `machines.enrollment_ttl`, kept as a SHA-256) with which the machine registers its own key, so no secret crosses between them:

```sh
# The backend makes the machine, and a code for it.
curl -X POST https://auth.example.com/v1/machines -H "Authorization: Bearer sk_..." \
  -d '{"kind":"agent","displayName":"Ada's assistant","ownerUserId":"…","scopes":["chat.write"]}'
# {"machineId":"machine_0193…","kind":"agent",…}
curl -X POST https://auth.example.com/v1/machines/machine_0193…:createEnrollmentCode -H "Authorization: Bearer sk_..." -d '{}'
# {"code":"enroll_…","expireTime":"…"}
```

```go
// On the machine, once: make a key, register it with the code, keep both.
key, _, err := ward.GenerateMachineKey()
enrolled, err := ward.EnrollMachine(ctx, nil, "https://auth.example.com", code, key, hostname)
pemKey, err := ward.MarshalMachineKey(key) // store it where only the machine reads it

// Then, at every start: a token source that renews before expiry.
tokens, err := ward.NewMachineTokens(ward.MachineConfig{
    Issuer: "https://auth.example.com", MachineID: enrolled.MachineID, Key: key,
})
token, err := tokens.Token(ctx) // an access token of the app; send it as Bearer
```

`Token` renews a token once it has a fifth of its lifetime left. One caller asks ward while the others keep the token in hand. If ward cannot be reached, the token serves until it expires, and ward is asked again at most every five seconds. Only callers without an unexpired token wait for ward, and they share one request.

**Tokens.** A machine gets a token by the client credentials grant of `/oauth2/token`, authenticated by `private_key_jwt` ([RFC 7523](https://www.rfc-editor.org/rfc/rfc7523)): `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer` and a `client_assertion` JWT that the machine signs with `kid` its key ID, `iss` and `sub` its ID, `aud` ward's issuer or token endpoint, a `jti` used once, and an `exp` at most 5 minutes ahead. `scope` narrows the scopes, and `audience`, if given, must be the machine's app. The answer is an access token of the app, `typ: at+jwt`, signed with ward's usual keys and lasting `machines.token_ttl`, with no refresh token and no ID token: the machine signs a new assertion when it needs another. Errors are OAuth's: `invalid_client` (401) for an assertion that is not good, a replayed one, an unknown or expired key, a disabled machine or an owner who may no longer sign in; `invalid_scope` and `invalid_target` (400); 429 past `rate_limits.machine_tokens`. A request with an `Origin` header, Basic authentication or a `client_secret` is refused, and so is a repeated parameter.

A machine's token carries `sub` its ID, `aud` its app, `client_id` its ID, `principal_type: machine`, `machine_kind`, `device_id` the key it signed with, `owner_id` when a user owns it, `roles`, `org_id` and `org_roles`, and `scope`. It has no `sid`, no address and no username. ward's own user API, `/v1/me…` and userinfo refuse it, and it cannot sign in, refresh, or use passkeys, codes or providers: those are for people.

**Managing them.** The backend creates, lists, reads, updates, disables, enables and deletes machines, adds and deletes keys, makes enrollment codes and reads each machine's events (`created`, `updated`, `enrolled`, `key_added`, `key_removed`, `disabled`, `enabled`, `token_rejected`, with the address and user agent, kept `events.retention`). A signed-in user lists the machines they own and may disable or delete them, or delete a key; only the backend enables one again. Deleting a user deletes the machines they own. Every create, change (including disabling and enabling) and delete is told as `machine.created`, `machine.updated` and `machine.deleted`, by webhook and over NATS, as the user events are. In Go, `App.Machines` of the [SDK client](#calling-ward-from-a-backend) is the gRPC `MachineService`.

## Verifying access tokens

Your app's API checks each request's access token with ward's public keys; it does not call ward per request. In Go, build one verifier at startup. It caches the keys and fetches them again when a token names a new one, so key rotation needs nothing from your app:

```go
verifier, err := ward.NewVerifier(ward.VerifierConfig{
    Issuer: "https://auth.example.com",
    Apps:   []string{shopID, blogID}, // the audiences accepted; tokens of other apps are rejected
})
if err != nil {
    return err
}
```

It fetches the keys from `<issuer>/.well-known/jwks.json`, requires `typ: at+jwt`, and maps the claims to a `ward.Identity` in one way for every service: `Identity.Pass()` gives the [seal/pass](https://github.com/luminyra/seal) identity that services pass on to each other, with the session ID as its device when the token names no device, and `ward.IdentityFromPass` reads one back. Behind a gateway that checks the token and sends `Identity-*` headers signed as `seal/pass` describes, give the verifier the gateway's `GatewaySecrets`: `AuthenticateRequest`, `HTTP` and the gRPC `Authenticate` then take those headers (from the call's metadata, for gRPC), and the token when there are none. `ward.MetadataCarrier` reads and writes them in gRPC metadata as a `pass.Carrier`, and `ward.GatewayHeaders` lists them for an HTTP-to-gRPC gateway to forward.

Then let its middleware check every request, and read the user from the context:

```go
// A plain net/http handler: requests without a valid token get 401.
handler = verifier.HTTP(handler)

// A gRPC or trans service: methods declared public skip the check.
unary, stream := mw.ServerChain(mw.Recover(logger),
    mw.Authenticate(verifier.Authenticate), mw.Authorize(seal.RequireScopes))

// In the handler:
who, _ := ward.FromContext(ctx)
orders := ordersOf(who.UserID) // key your app's own tables by it
```

The verifier is one of [seal](https://github.com/luminyra/seal), and `mw` is [`trans/rpc/mw`](https://github.com/luminyra/trans). To include the user ID in your logs, add `seal.LogAttrs` to an [obs](https://github.com/luminyra/obs) log handler. Any other JWT library works the same way: fetch the JWKS, then check the signature, `iss`, `aud` and `exp`.

| Claim | Value |
|---|---|
| `iss` | The `issuer` setting |
| `sub` | The user ID |
| `aud` | The app ID |
| `exp`, `iat`, `jti` | Expiry, issue time and token ID |
| `sid` | The session ID |
| `email`, `email_verified` | The user's address, and whether it was confirmed; absent without one |
| `preferred_username` | The username; absent without one |
| `phone_number`, `phone_number_verified` | The number, and whether it was confirmed; absent without one |
| `device_id`, `platform` | The session's device, as its client told at sign-in; absent when it told nothing |
| `roles` | The user's [roles](#organizations-and-roles) in the app; absent without any |
| `org_id`, `org_roles` | The organization the session speaks for and the user's roles in it; absent without one |
| `principal_type`, `machine_kind`, `owner_id`, `client_id` | Only in a [machine's](#machines) token: `machine`, its kind, the user who owns it if any, and its ID |

The token header has `typ: at+jwt`. Verify with the keys of `/.well-known/jwks.json`, which are those of access tokens alone; a library that takes its keys from OpenID Connect discovery gets those of ID tokens too, and must then require that `typ`. ward lets users sign in before they verify their address; check `email_verified` where it matters. `sid` is the claim OpenID Connect registers for a session; `device_id` and `platform` are ward's own. A service that holds connections open, such as a gateway of long-lived connections, keys each connection by `sid` and closes it when a `session.ended` event names that session, rather than wait for the token to expire.

## Hearing of changes

ward tells of every change to an app's users, every session that ends and every change of a session's push tokens, by webhook, and over [NATS](#events-over-nats) when it is configured. Give an app as many webhooks as the services that need to hear, up to 20, each with the event types it takes:

```sh
curl -s "${admin[@]}" -d '{"url":"https://api.example.com/hooks/ward","enabled":true}' "$base/v1/apps/${app}/webhooks"
# {"webhook":{"webhookId":"…","url":"…","eventTypes":[],"enabled":true,…},"secret":"whsec_..."}
curl -s "${admin[@]}" -d '{"url":"http://gateway.internal/hooks/ward","eventTypes":["session.*"],"description":"gateway","enabled":true}' \
  "$base/v1/apps/${app}/webhooks"
```

The URL is `https`, or `http` to a host that only a private network reaches: loopback, a private address, a name without a dot, or one ending in `.internal`, `.local` or `.svc`. `eventTypes` lists the types the webhook takes, each exact, such as `session.ended`, or a prefix ending in `*`, such as `user.*`; none takes every type, those ward adds later included. The secret is shown only when the webhook is created and when it is rotated. A webhook is sent nothing until `enabled` is true, when it is created or later, so that it can be set up before its receiver is ready.

| Call | What it does |
|---|---|
| `GET /v1/apps/{app}/webhooks`, `GET …/webhooks/{id}` | List the app's webhooks, or read one. Secrets are never shown. |
| `PATCH …/webhooks/{id}` | Change any of `url`, `eventTypes` (as `{"patterns":[…]}`), `description` and `enabled`; a webhook that is not enabled is sent nothing, and nothing is kept for it. |
| `POST …/webhooks/{id}:rotateSecret` | Make a new secret, returned once. For 24 hours requests carry a signature of the old secret too, so the receiver can switch over. |
| `DELETE …/webhooks/{id}` | Delete the webhook and what it has yet to be sent. |

The operator may add webhooks of their own in the [configuration](#configuration), under `webhooks`, which take the events of the apps they name, or of every app, such as for an audit log. Each is posted to only with `enabled = true`; one without it is ignored and not checked, so that a half-filled or stale entry never stops ward. A reload applies them at once.

Every webhook that takes an event gets a copy of it, with the same `Webhook-Id`, the event's ID.

```json
{
  "type": "user.updated",
  "timestamp": "2026-03-01T09:30:00Z",
  "data": {
    "appId": "…",
    "userId": "…",
    "user": {"userId": "…", "email": "ada@example.com", "emailVerified": true, "username": "ada", "displayName": "Ada", "picture": "u1/ada.webp"}
  }
}
```

`type` is `user.created`, `user.updated` or `user.deleted`, and `user` is the user as they are after it, so store what you are given. A field that is empty or false, such as `disabled`, is left out. The phone number is never in an event: ask for it, with `GET /v1/apps/{app}/users/{user}`. Of a deleted user there is the `userId` and nothing else, so keep what you must find again, such as their [picture](#accounts), under that ID. `user.updated` means something in `user` changed; a new password or sign-in is not one. Apps that share a pool each hear of every change to its users. Deleting an app sends nothing for its users, machines or sessions, but [`app.deleted`](#when-an-app-is-deleted) for them all. More types may be added: answer 2xx to any you do not know.

`session.ended` tells that a session can no longer be used, so that a service holding its connections closes them, and a backend stops pushing to its device:

```json
{
  "type": "session.ended",
  "timestamp": "2026-03-01T09:30:00Z",
  "data": {
    "appId": "…", "userId": "…", "sessionId": "…", "reason": "replaced", "endTime": "2026-03-01T09:30:00Z",
    "device": {"deviceId": "6f1c2a9e-…", "platform": "ios", "name": "Ada's iPhone", "model": "iPhone16,2", "appVersion": "1.4.0"}
  }
}
```

`sessionId` is the `sid` of the session's access tokens, and the `device` fields are empty for a client that told nothing. `reason` says why it ended:

| Reason | The session ended because |
|---|---|
| `logout` | Its refresh token signed out. |
| `revoked` | The user ended it, or all their sessions, from a signed-in client. |
| `replaced` | The device signed in again, or another device of the platform did under a `replace` rule. |
| `session_limit` | A newer sign-in took the user over `maxSessions`. |
| `password_changed`, `password_reset` | The user changed their password elsewhere, or reset it. |
| `password_removed` | A code proved the account's address or number for the first time, which removes a password someone else may have set. |
| `two_factor_enabled` | The user turned two-factor authentication on elsewhere. |
| `user_disabled`, `user_deleted` | The operator disabled the user, or the account was deleted, after which `user.deleted` follows. |
| `token_reused` | A replaced refresh token came back, so it leaked. |
| `expired` | It was not refreshed in time, or reached the longest that [its app](#sign-in-policies) or `tokens.session_ttl` lets it last. ward finds these hourly, so the webhook may come up to an hour after `endTime`. |

`session.push_tokens_changed` tells that an open session has other [push tokens](#devices-and-push) than before, so that a sender which caches them reads them again:

```json
{
  "type": "session.push_tokens_changed",
  "timestamp": "2026-03-01T09:30:00Z",
  "data": {"appId": "…", "userId": "…", "sessionId": "…", "providers": ["apns", "apns_voip"]}
}
```

`providers` are those the session has a token of since, none when it has none left. The tokens themselves are not sent: read them from `pushTargets`. It follows a registration, a clear, a token moving to another session, which tells of both, and `:unregisterPushToken`; a client that registers the token it already has tells nothing. A session that ends takes its tokens with it, which `session.ended` alone tells.

`report.created` tells that one user reported another, and `report.settled` that the operator closed the [case](#reports-of-users), from v0.37.0:

```json
{
  "type": "report.settled",
  "timestamp": "2026-03-01T09:30:00Z",
  "data": {"appId": "…", "userId": "…", "caseId": "…", "resolution": "upheld", "reason": "…", "reportCount": 3, "settleTime": "2026-03-01T09:30:00Z"}
}
```

`userId` is who was reported, and `resolution` is `upheld` or `dismissed`. `report.created` has the same `userId` and `caseId`, with `reportId`, `reporterId`, `kind` and `createTime`. What a reporter wrote is never in an event.

The other ends are told within a second or so of the change, with the retries below should the receiver fail.

Requests are signed as [Standard Webhooks](https://www.standardwebhooks.com) describes, so its libraries verify them. In Go, `ward.Webhook` verifies and decodes them, with the types of [`github.com/luminyra/ward/event`](https://pkg.go.dev/github.com/luminyra/ward/event), a module that depends on dove/envelope alone:

```go
events := ward.Events{
    User: func(ctx context.Context, m event.Message[event.UserData]) error {
        if m.Type == event.UserDeleted {
            return store.DeleteUser(ctx, m.Data.UserID)
        }
        return store.SaveUser(ctx, m.Data.User)
    },
    SessionEnded: func(ctx context.Context, m event.Message[event.SessionData]) error {
        return connections.Close(ctx, m.Data.SessionID)
    },
    PushTokensChanged: func(ctx context.Context, m event.Message[event.PushTokensData]) error {
        return pushTargets.Forget(ctx, m.Data.UserID)
    },
}
handler, err := ward.Webhook{
    Events: events,
    // The secrets of the webhooks that post here, by app, as created or rotated.
    AppSecrets: map[string][]string{shopID: {shopSecret}, blogID: {blogSecret}},
}.Handler()
if err != nil {
    return err
}
mux.Handle("/hooks/ward", handler)
```

`Secrets` takes secrets that any app's events may be signed with, such as those of one webhook of the operator's. A request is accepted when a signature matches a secret of its app, or one of `Secrets`, so list the new secret beside the old while rotating. An error from a function makes ward send the event again; `m.ID` is the event's ID, the same in every copy and over NATS, to tell a repeat.

Answer with any 2xx status within 10 seconds; redirects are not followed. Otherwise ward tries again after 5 seconds, then twice as long each time up to an hour, or after the wait a `Retry-After` header asks for if longer, and logs and drops a webhook that still fails when it is three days old. `ward.Webhook` answers 204 to an event it cannot decode, after logging it, as no retry would help. A backend that accepts none of a round of attempts is left alone for as long as a retry waits, longer after each such round in a row. A webhook is committed together with the change it tells of, so none is sent for a change that failed or forgotten when ward restarts. One may arrive twice, with the same `Webhook-Id`.

Each webhook's events are sent apart from every other webhook's, so a slow or failing receiver delays no one else's. ward sends up to eight of a webhook's at a time: those of one user arrive in order, those of different users in any order. An undelivered one holds back that user's later ones, so after an outage some may take up to an hour to arrive. A webhook hears only of what happens after it is created or turned on. ward queues and sends them with [hail](https://github.com/luminyra/hail).

ward posts to whatever address the URL leads to, private ones included, since only the operator sets webhooks: unlike hail's default, it does not refuse internal addresses.

### Events over NATS

With `nats.url` set, ward also publishes every event to NATS JetStream, whatever webhooks there are: the same JSON body, with the event's ID as the message ID. An event is staged in ward's database with the change it tells of, and a relay publishes it from there, so none is lost when NATS or ward is down, and each arrives at least once. JetStream drops a copy published again within two minutes, by its `Nats-Msg-Id`.

| | |
|---|---|
| Subject | `<nats.subject_prefix>.<app ID>.<type>`, such as `ward.events.0193….session.ended`. Subscribe to `ward.events.<app ID>.>` for one app's events, `ward.events.>` for all, or `ward.events.*.user.>` for the users of every app |
| Stream | `nats.stream`, `WARD_EVENTS`, which ward creates over `<prefix>.>` when it is missing, also when it is deleted while ward runs, keeping events `nats.max_age`, 7 days; an existing stream is left as it is |
| Headers | `Ward-Event-Type`, the type; `Ward-App-Id`, the app; `Dove-Id`, the event's ID; `Dove-Key`, the ID of the user, machine or app, which orders its events; `content-type`, `application/json` |
| Body | Exactly a webhook's body: `type`, `timestamp` and `data` |

In Go, consume them with [dove](https://github.com/luminyra/dove) and the same `ward.Events`. A service of the platform, which reads the events of every app:

```go
consumer, err := nats.NewConsumer(nats.Config{JS: js, Stream: "WARD_EVENTS"},
    nats.Subscription{Topic: ward.Subjects("", ""), Group: "gateway"}, events.Dove(), dove.ConsumerConfig{}) // ward.events.>
// Start it, or run it with srv.
```

The backend of one app, with a consumer that the operator made for it:

```go
events.AppID = appID // drops, and logs, what is of another app
consumer, err := nats.NewGrantConsumer(conn, nats.Grant{Stream: "WARD_EVENTS", Consumer: "shop"}, events.Dove(), dove.ConsumerConfig{})
```

A function's error has dove deliver the event again; a body that is not an event, or whose data does not match its type, is dropped as permanent. The subjects, headers and types are in `github.com/luminyra/ward/event`: `event.Subject`, `event.Subjects`, `event.Filter`, `event.HeaderType`, `event.HeaderApp`. An empty app takes every app's events, and `event.Filter("", "", "user.deleted")` the deleted users of all.

Every event says its app in `data.appId` and whom it is about, a user or a machine, in `data.userId`. Apps that share their users each get an event of their own, with an `appId` and an ID of its own, so a service that reads the events of all of them hears of one change once per app. To let an app read its own events alone, give it a NATS account of its own and make its consumer, as [dove describes](https://github.com/luminyra/dove#let-an-app-read-its-own-events-alone): permissions in ward's account are not enough.

### When an app is deleted

`app.deleted` tells that an app is gone for good, with its sessions, its machines and its users, but for those that other apps share. None of them gets an event of their own, so a service deletes what it keeps of the whole app:

```json
{
  "type": "app.deleted",
  "timestamp": "2026-03-01T09:30:00Z",
  "data": {"appId": "…"}
}
```

It goes over NATS and to the webhooks of the [configuration](#configuration) that take it. The app's own webhooks are deleted with the app, and hear nothing, so none can ask for this type alone. An app that shares its users with others is told of all the same: the users stay, and what services keep of them for this app goes. Luminyra's services hear it with their `ward.events`, and each says in its README what it deletes.

## Names and icons of apps

An app's name and icon are set at ward, and shown on its login page and wherever another service names the app. The console has both in the app's settings; by the API:

```sh
printf '{"image":"%s"}' "$(base64 < icon.png | tr -d '\n')" |
  curl -s "${admin[@]}" "$base/v1/apps/${app}:setIcon" -d @-
# {"appId":"…","name":"Shop","iconUrl":"https://auth.example.com/oauth2/apps/…/icon/6c9ced…/128.png",…}
```

- **What ward takes.** A PNG, JPEG or WebP image that is not animated, by its content and not by what it is said to be, of at most 2 MB and 128 to 2048 pixels wide and high. It takes no SVG, and fetches nothing from an address. ward reads the size before it decodes the image, decodes one at a time, refuses a JPEG of more than 100 scans, turns a photo as its camera says, cuts it to a square around the middle and encodes it anew as PNG images of 64, 128 and 256 pixels. Nothing else of the file is kept, its metadata included. A proxy in front of ward has to let a body of 3 MB through.
- **Where it is.** ward serves the images itself, without a sign-in, at `/oauth2/apps/{app_id}/icon/{digest}/{size}.png`, with `nosniff`, a `Content-Security-Policy` that allows nothing, and `Cache-Control: public, max-age=31536000, immutable`, so that browsers and a CDN in front of ward keep them. Another icon has another digest, and so another URL; the old one leads to the new icon where it is not cached. A cache may keep an icon that was removed.
- **Reading them.** `GET /oauth2/apps?app_id=<id>&app_id=<id>` answers anyone, from any origin, with the names and icons of up to 50 apps, `{"apps":[{"app_id":"…","name":"Shop","icon_url":"…"}]}`; `icon_url` is empty without an icon, and an ID that is no app's is left out. It lists no apps by itself. It may be cached for a minute, and an instance of ward keeps apps for `auth_cache.ttl`, so that a change shows within a minute or two. Both addresses count against `rate_limits.client_ip`, except the current icon of an app that the instance has in its cache, as the first of the two leaves it there. In Go, `ward.AppProfiles` of the [sdk](sdk/go/README.md) reads it; Luminyra's consoles do from the browser.
- **Who changed it.** `GET /v1/apps/{app_id}/events` lists `icon_set` and `icon_removed`, among the events of [secret keys](#calling-ward-from-a-backend), newest first, with the time, the operator's user ID, empty for the admin token, and their address and User-Agent. They are kept for `events.retention`, and go with the app.

## The web console

[Deck](https://github.com/luminyra/deck) manages every app from the browser at `#/ward`. It covers its users, organizations, machines, sign-in, providers, emails, webhooks, secret keys and settings. It is a static site, built and deployed apart from ward, in English and Chinese. It opens at [ward's login page](#signing-in-at-ward), where operators sign in, with their two-factor code if they turned that on, so the admin token never reaches a browser.

Deck signs in to an operator app. Users with the `ward.admin` role in that app can administer ward. [`ward bootstrap`](#the-first-administrator) makes that app and its first operator, with the console at `https://console.example.com`:

```sh
ward bootstrap -config ward.toml -console https://console.example.com -admin root
```

Then [deploy Deck](https://github.com/luminyra/deck#deploy). In Deck's image, set `WARD_ISSUER` to the public issuer, `DECK_APP` to the printed client ID and `WARD_SERVER` to the ward service root reachable from the container. Keep ward's own login page available at the issuer. To let users of an app you have be operators, create the console's app yourself with `shareUsersWith`, give it the console's address, with the trailing `/`, as redirect URI and its origin as allowed origin, give a user the role `ward.admin` in it, and name it in [`console.app`](#configuration) and in the console's `config.json`.

- **What an operator may do.** With an access token of the console app, everything the admin token may, for as long as they hold a role of `console.roles`: roles are read at each call, so taking one away works at once. Operators are not held to `rate_limits.client_ip` once ward knows them. Their calls stay in the access log, with the user's ID.
- **Acting for an app.** Roles, organizations and machines belong to an app's backend, which calls with the app's secret key. An operator, by either credential, reaches the same methods by naming the app in the `X-Ward-For-App` header, as the last command does.
- **Keep it apart.** Whoever holds a full secret key of the console app can make operators, so issue none. One that [only reads](#calling-ward-from-a-backend) cannot, and lets bell find the operators to tell of what waits for them. Anyone in its pool can sign in to it, and is then told they have no access.

### Operating ward from an AI

`POST /console/mcp`, on the same listener, serves what Deck's pages of ward do as tools of the [Model Context Protocol](https://modelcontextprotocol.io), such as `list_users`, `set_sign_in` and `delete_app`. Deck's own MCP server finds it there; clients sign in to that one, by [MCP clients](#mcp-clients).

- **Who may.** It takes the operator's access token of the console app, and answers 401 without one. The admin token is refused with 403, since it stands for no user. Each call goes through the same API as Deck's, so roles, validation, limits and errors are the same: whoever holds no role of `console.roles` is refused, and an operator's AI may delete whatever the operator may.
- **Acting for an app.** The tools for roles, organizations and machines take an `appId` in place of `X-Ward-For-App`.
- **Telling it apart.** [Security events](#signed-in-users), the events of an app and the access log name the operator, and a User-Agent of `mcp` followed by the client's.
- **What it has not.** Uploading an app's icon, and what Deck has no page for. New secrets are in the answer of the call that made them, and never in the log.

The tools are declared in `internal/port/console`. A new RPC needs a tool there, or a reason to have none, or a test fails.

## Managing users and apps

The operator finds and manages any app's users:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}/users?identifier=ada@example.test"
curl -s "${admin[@]}" -d '{}' "$base/v1/apps/${app}/users/${user_id}:disable"
```

`identifier` finds a user by email address, username or phone number. The list is oldest first, 50 users a page unless `pageSize` says otherwise, at most 200; pass `nextPageToken` as `pageToken` for the next. Disabling a user ends their sessions, voids their emailed links and stops them signing in until they are enabled again. From v0.37.0 it takes a `reason`, of up to 500 characters, and an `endTime`, such as `2026-03-08T00:00:00Z`, when ward enables them by itself, within a minute or so. The user's apps read both as `disableReason` and `disableEndTime`, and disabling again changes them. Whoever signs in to a disabled account with the right password, code, passkey or provider gets `ACCOUNT_DISABLED`, with the `endTime` but not the reason; anyone else learns nothing of it. `:update` changes a user's `displayName` and [`picture`](#accounts), whichever is given, such as to take one down. `:setPassword` gives a user a new `password`, for one who cannot reset it by mail: it ends their sessions, voids their emailed links and mails them a notice. Deleting removes them for good, without mailing them.

### Sign-in policies

Available from v0.38.0. The operator sets these while ward runs, and a change holds at once on every instance. What is not set is as the configuration says, or else the default here. The bounds are fixed, so that no setting leaves accounts unguarded.

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}:setPasswordPolicy" -d '{"minLength":12,"breachCheck":true}'
curl -s "${admin[@]}" "$base/v1/apps/${app}:setSessionPolicy" -d '{"idle":"604800s","lifetime":"2592000s"}'
curl -s "${admin[@]}" "$base/v1/apps/${app}:setAccountRates" \
  -d '{"loginPerSource":{"max":5,"window":"3600s"},"loginPerAccount":{"max":20,"window":"3600s"}}'
```

| Call | Field | Bounds | Unless set |
|---|---|---|---|
| `:setPasswordPolicy` | `minLength` | 8 to 64 characters | 10 |
| | `breachCheck` | Needs `passwords.breach_check_url`, else `NO_BREACH_API` | On with that URL |
| `:setAccountRates` | `loginPerSource`, `loginPerAccount` | `max` 3 to 50 and 10 to 200, `window` 30 minutes to a day | `rate_limits.login` |
| | `mailPerSource`, `mailPerAccount` | `max` 1 to 20 and 1 to 60, `window` 10 minutes to a day | `rate_limits.mail` |
| `:setSessionPolicy` | `idle`, `lifetime` | An hour to 365 days, `idle` no longer than `lifetime` and longer than `tokens.access_ttl` | `tokens.refresh_ttl`, `tokens.session_ttl` |
| `:setCodePolicy` | `lifetime` | 1 to 30 minutes | 10 minutes |
| | `maxAttempts` | 3 to 10 | 5 |
| `:setDeviceLoginLifetime` | `lifetime` | 1 to 10 minutes | 3 minutes |
| `:setTextRate` | `perApp` | `max` 1 to 100000, `window` a minute to a day | `rate_limits.texts.per_app` |

- **Whose they are.** Users have one account and one password in every app with the same `poolId`, so the first two calls set them for all of those apps. Sessions, codes, approvals and texts belong to one app, and so do the others.
- **Each call replaces** all that it sets, and one without fields returns to the defaults. The two session times are set together, as are the two rates of a pair, of which the one per account is no lower. Times are whole minutes. `App` shows what holds, with `customized` where that can differ from the configuration.
- **Open sessions.** A refresh token lasts as long as it did when it was given; the next refresh gives one with the new `idle`. A shorter `lifetime` holds for open sessions too, counted from their sign-in: one that is older ends when it is next refreshed, or when its refresh token runs out. A longer `lifetime` is for new sessions only. Going back to the configuration's times moves no open session's end.
- **Codes and approvals** that are on their way keep the `lifetime` they began with. `maxAttempts` holds for them at once.
- **Limits** count on when `max` changes, and start anew with another `window`. What one client address may do over all accounts stays in the configuration, as do the limits on entering codes and second factors.

A page that signs users up asks for what it has to say, naming its app and without anyone signed in. The answer tells nothing of the limits:

```sh
curl -s "${user[@]}" "$base/v1/accountRules"
# {"minPasswordLength":12,"maxPasswordLength":128,"signIn":["password"],"signUp":["email"],"admission":"open"}
```

### Reports of users

Available from v0.37.0. An app whose users can report one another passes each report on, and the operator looks at them in one place, such as [Deck](https://github.com/luminyra/deck). The app's backend sends it, and decides who may report whom and how often:

```sh
curl -s -H "Authorization: Bearer ${secret_key}" -d '{"reporterId":"…","kind":"harassment","note":"…"}' "$base/v1/users/${user_id}:report"
# {"caseId":"…","duplicate":false}
```

`kind` is the app's own word for what is wrong, and `note` what the reporter adds, up to 1,000 characters. The open reports of a user in an app make one case. The same reporter again changes nothing while it is open, and answers `duplicate`.

| Call | What it does |
|---|---|
| `GET /v1/apps/{app}/reportCases` | List the open cases, or with `settled=true` the settled ones, and with `userId` those of one user. |
| `GET …/reportCases/{case}`, `GET …/reportCases/{case}/reports` | Read a case, and who reported what. |
| `POST …/reportCases/{case}:settle` | Close it: `{"upheld":true,"reason":"…"}`, or without `upheld` when the reports are wrong. The `reason` is required to uphold. |

Settling does nothing to the user: disable them, for a time or for good, or take down their name or picture. The app hears `report.created` of each report and [`report.settled`](#hearing-of-changes) once for the case, by whose `caseId` it finds the reporters to tell. Reports go with the account of whoever made them, and cases with the account they are about. Settled ones are kept for `events.retention`.

### Moving users in

To bring users from another system, create each with the password hash that system stored:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}/users" \
  -d '{"email":"ada@example.com","displayName":"Ada","emailVerified":true,"passwordHash":"$2b$10$..."}'
```

`passwordHash` is an Argon2id PHC string (`$argon2id$v=19$m=…,t=…,p=…$salt$hash`) with `m` up to 131072 (128 MiB) and `t` and `p` up to 16, or a bcrypt hash (`$2a$`, `$2b$` or `$2y$`) of cost 4 to 14. Users sign in with the password they had, even one ward's policy would now refuse, and ward replaces the hash with its own at their first sign-in. Leave it out for hashes of other kinds: the user then sets a password with the reset link, unless you give them one as `password`, which follows the rules of sign-up. Set `emailVerified` only for addresses the old system confirmed.

A user is created with any of `email`, `username` and `phone`, and at least one, though one with a `username` alone needs a `password` or `passwordHash`, having no other way to sign in; set `phoneVerified` only for numbers the old system confirmed.

`picture` takes the user's [picture](#accounts), a URL or a key.

No mail is sent. An identifier that already has an account is refused with `EMAIL_TAKEN`, `USERNAME_TAKEN` or `PHONE_TAKEN` and left as it is, and so is a username that is [held](#accounts) for whoever left it, so a move that stopped half way can run again and skip those. Webhooks created beforehand hear of every user created.

**Providers they signed in with.** A user moved in keeps the [providers](#google-apple-and-other-providers) they signed in with there, [WeChat](#wechat) included, given in `identities` when creating them, or afterwards one at a time:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}/users" -d '{"username":"wx_ada","displayName":"Ada",
  "identities":[{"provider":"wechat","unionId":"oUnion…","openIds":{"wxfedcba9876543210":"oMp…"}}]}'
curl -s "${admin[@]}" "$base/v1/apps/${app}/users/${user_id}/identities" \
  -d '{"provider":"google","subject":"1234567890","email":"ada@example.com"}'
```

`provider` is the ID of one of the app's providers, which must be set first. An OpenID Provider's identity takes its `subject`, the `sub` it gave. A WeChat identity takes the person's `unionId`, their `openIds` by the AppID of each WeChat app, at most 20, or both: openids of apps the provider does not sign in with, such as a Mini Program's, are kept too, for payments. Give the unionid wherever the old system had it, since an openid alone signs in only through its own app, until WeChat tells the unionid. `email` is optional, to tell the identity apart. A user with an identity needs neither with a username alone. An identity that another account has, by its subject, unionid or an openid, is refused with `IDENTITY_TAKEN`, and creating a user with one creates nothing; importing one the user has already is no error and adds the openids it did not have. `GET /v1/apps/{app_id}/users/{user_id}/identities` lists what a user has.

A failed sign-in always takes at least 250 ms, so that its timing tells nothing. Checking a costly hash, such as bcrypt of cost 12 or more or Argon2id with many times ward's `m=19456,t=2`, can take longer, which could reveal that such an account exists until its owner has signed in once. Such checks also take up more of the room that all sign-ins share, since ward hashes only as many passwords at a time as it has CPUs.

`POST /v1/apps/{app_id}:delete` removes an app with every session and key it has, and with its users unless another app shares them. It cannot be undone, so the request repeats the app's name as `confirmName`. The services that hear ward's events are told with [`app.deleted`](#when-an-app-is-deleted), and delete what they keep of the app.

### Wording the emails

ward writes its emails in English and in Simplified Chinese, in the [language of the request](#languages) that causes them. An app can replace the subject and text of any of them, in any language:

```sh
curl -s "${admin[@]}" "$base/v1/apps/${app}/mailTemplates"
curl -s "${admin[@]}" -d '{"subject":"欢迎加入 {{.AppName}}","text":"请打开链接验证邮箱：\n\n{{.Link}}\n"}' \
  "$base/v1/apps/${app}/mailTemplates/verify_email:set"
```

The list gives each email as the app sends it now, with `custom` set on the replaced ones, so ward's own wording is there to start from. `:reset` returns to it. The emails are `verify_email`, `account_exists`, `reset_password`, `password_changed`, `change_email`, `email_change_requested`, `email_changed`, `account_deleted`, `verification_code`, `phone_changed`, `two_factor_enabled`, `two_factor_disabled`, `passkey_added`, `passkey_removed`, `identity_linked` and `identity_removed`.

A subject, of at most 200 characters, and a text, of at most 10,000, are plain text with these placeholders:

| Placeholder | Stands for |
|---|---|
| `{{.AppName}}` | The app's name |
| `{{.To}}` | The address the email goes to |
| `{{.Link}}` | The link to open, in `verify_email`, `reset_password` and `change_email`, whose text must include it |
| `{{.LinkHours}}` | For how many hours that link works, in the same three |
| `{{.NewEmail}}` | The requested or new address, in `email_change_requested` and `email_changed` |
| `{{.Code}}` | The one-time code, in `verification_code`, whose text must include it |
| `{{.CodeMinutes}}` | For how many minutes the code works, in the same one |

A template that holds any other `{{` is refused when it is set, as is a subject with `{{.Link}}` or `{{.Code}}`, since ward logs the subject of each email it sends. A replaced email is sent as written, whatever the language of the request, and the list shows ward's own wording in English.

### Mail through bell

ward sends mail through its own SMTP server unless `mail.transport` is `bell`: then it hands each mail to [bell](https://github.com/luminyra/bell), the notification service, which holds the mail server's credentials and shows what became of it:

```toml
[mail]
transport = "bell"

[mail.bell]
url = "http://bell.internal:9100/hooks/ward/mail"  # bell's internal listener
secret = "whsec_…"                                 # one of bell's ward.mail.secrets
```

ward still words the mail. bell gets it as a signed webhook with its subject, text and recipient, the app and the email's name, whether it holds a link, a code or neither, and when that expires; keep the way between them private, or use https. The sender is that of bell's app, not `smtp.from`.

While bell cannot be reached, mail waits in ward's outbox and is tried again at least every minute until its link or code expires. Each try has the same webhook ID, so bell sends a mail once. Mail that bell answers it can never send, with 413 or 422, is logged at `error` and dropped.

ward never changes between the two by itself. The `smtp` section stays required, so that setting `transport` back to `smtp` and restarting is all it takes; mail that waits in the outbox then goes that way.

### Languages

ward answers in the language of the request's `Accept-Language` header, or, over gRPC, of its `accept-language` metadata: error messages, validation messages and emails. It speaks English, the default, and Simplified Chinese (`zh-CN`); Traditional Chinese readers get English. Only the messages change: the `code`, `reason` and `field` of an error stay the same, so programs should read those.

A backend that calls ward for a user should pass on the user's `Accept-Language`, or their emails arrive in English.

## API

The HTTP paths below map one to one onto the gRPC services in [`api/proto`](api/proto): `ward.user.v1.UserService` (`/v1/users…`) and `UserAdminService` (`/v1/apps/{app_id}/users…`), `ward.account.v1.AccountService` (`/v1/me…`), `ward.session.v1.SessionService` (`/v1/sessions:*`), `ward.access.v1.AccessService` (`/v1/organizations…` and roles), `ward.machine.v1.MachineService` (`/v1/machines…` and `/v1/me/machines…`) and `ward.app.v1.AppService` (the rest of `/v1/apps…`). Requests and responses are JSON with camelCase field names.

| Method and path | Who may call | Purpose |
|---|---|---|
| `GET /v1/accountRules` | Browser, backend | Read what a sign-up or reset page needs to say: the length of passwords, the ways to sign in and who may sign up. |
| `POST /v1/users:register` | Browser, backend | Sign up with an address or a username. Answers `{}` whether or not an address is taken. |
| `POST /v1/users:verifyEmail` | Browser, backend | Confirm an address with the `token` from the link and the account's `password`, or with `discardCredentials` when someone else set that one. |
| `POST /v1/users:resendVerificationEmail` | Browser, backend | Mail a new verification link. |
| `POST /v1/users:requestPasswordReset` | Browser, backend | Mail a password reset link. |
| `POST /v1/users:resetPassword` | Browser, backend | Set a new password with the token from the link, ending every session. |
| `POST /v1/users:confirmEmailChange` | Browser, backend | Move an account to its new address with the `token` from the link and the account's `password`. |
| `GET /v1/users/{user_id}` | Backend | Read one of the app's users. |
| `POST /v1/users/{user_id}:update` | Backend | Change a user's display name and [picture](#accounts). |
| `GET /v1/users/{user_id}/identities` | Backend | List the providers' accounts that sign in to a user, with a WeChat user's unionid and openids. |
| `GET /v1/users/{user_id}/pushTargets` | Backend | List the push tokens of a user's open sessions. |
| `POST /v1/users:unregisterPushToken` | Backend | Clear a token its provider no longer accepts. |
| `POST /v1/users/{user_id}:report` | Backend | Pass on that another user [reported](#reports-of-users) them. |
| `POST /v1/users/{user_id}:setRoles`, `GET /v1/users/{user_id}/access` | Backend | Set a user's roles in the app, and read them with the user's organizations. |
| `GET /v1/access/users` | Backend | List the users who hold any of `roles` in the app and may sign in. |
| `GET /v1/access/key` | Backend | Tell what the key of the call is: its app, and whether it only reads. |
| `POST /v1/organizations`, `GET /v1/organizations`, `GET /v1/organizations/{organization_id}` | Backend | Create, list and read organizations. |
| `POST /v1/organizations/{organization_id}:rename`, `:delete` | Backend | Rename or delete one. |
| `GET /v1/organizations/{organization_id}/members` | Backend | List its members. |
| `POST /v1/organizations/{organization_id}/members/{user_id}:set`, `:remove` | Backend | Add a member or set their roles, and remove one. |
| `POST /v1/sessions:login` | Browser, backend | Sign in with an identifier and a password, optionally on a described device. |
| `POST /v1/sessions:sendCode` | Browser, backend | Mail or text a one-time code. |
| `POST /v1/sessions:signInWithCode` | Browser, backend | Sign in with the code, making the account if there is none. |
| `POST /v1/sessions:verifyFactor` | Browser, backend | Finish a sign-in with the second factor. |
| `POST /v1/sessions:beginPasskey`, `POST /v1/sessions:signInWithPasskey` | Browser, backend | Sign in with a passkey. |
| `POST /v1/sessions:beginDeviceLogin`, `:getDeviceLogin`, `:signInWithDevice`, `:cancelDeviceLogin` | The device that signs in | [Sign in from another device](#signing-in-from-another-device): begin, ask how it stands, collect the session, give up. |
| `POST /v1/sessions:refresh` | Browser, backend | Exchange a refresh token for new tokens. |
| `POST /v1/sessions:logout` | Browser, backend | End the session of a refresh token. |
| `/.well-known/openid-configuration`, `/oauth2/*` | OpenID Connect clients and browsers | [Sign in at ward](#signing-in-at-ward). |
| `GET /.well-known/oauth-authorization-server`, `POST /oauth2/register` | MCP clients | [Register and sign a user in](#mcp-clients). |
| `GET /v1/me` | Signed-in user | Read their profile. |
| `POST /v1/me:update` | Signed-in user | Change their display name and [picture](#accounts). |
| `POST /v1/me:setUsername` | Signed-in user | Set the username they sign in with. |
| `POST /v1/me:changePassword` | Signed-in user | Set a new password, ending their other sessions. |
| `POST /v1/me:changeEmail` | Signed-in user | Ask to move to another address. |
| `POST /v1/me:confirmEmailChange` | Signed-in user | Move there with the token from the link. |
| `POST /v1/me:changePhone`, `POST /v1/me:confirmPhoneChange` | Signed-in user | Add or change their phone number with a code texted to it. |
| `GET /v1/me/factors` | Signed-in user | Read whether two-factor authentication is on. |
| `POST /v1/me:enrollTotp`, `POST /v1/me:confirmTotp`, `POST /v1/me:disableTotp` | Signed-in user | Turn an authenticator app on or off. |
| `POST /v1/me:regenerateRecoveryCodes` | Signed-in user | Replace the recovery codes. |
| `POST /v1/me:beginPasskeyRegistration`, `POST /v1/me/passkeys` | Signed-in user | Add a passkey. |
| `GET /v1/me/passkeys`, `POST /v1/me/passkeys/{passkey_id}:delete` | Signed-in user | List and remove passkeys. |
| `GET /v1/me/identities`, `POST /v1/me/identities/{identity_id}:delete` | Signed-in user | List and disconnect [providers](#google-apple-and-other-providers). |
| `POST /v1/me:delete` | Signed-in user | Delete their account. |
| `GET /v1/me/organizations` | Signed-in user | List the organizations they belong to. |
| `POST /v1/machines`, `GET /v1/machines`, `GET /v1/machines/{machine_id}` | Backend | Create, list (optionally by `ownerUserId`) and read [machines](#machines). |
| `POST /v1/machines/{machine_id}:update`, `:disable`, `:enable`, `:delete` | Backend | Change a machine's name and grants, stop and restart its tokens, delete it. |
| `POST /v1/machines/{machine_id}/keys`, `POST /v1/machines/{machine_id}/keys/{key_id}:delete` | Backend | Register a public key of a machine, and remove one. |
| `POST /v1/machines/{machine_id}:createEnrollmentCode` | Backend | Make a one-time code with which the machine registers its own key. |
| `GET /v1/machines/{machine_id}/events` | Backend | List what happened to a machine, newest first. |
| `POST /v1/machines:enroll` | Anyone with a code | Register a machine's public key with an enrollment code. |
| `GET /v1/me/machines`, `POST /v1/me/machines/{machine_id}:disable`, `:delete`, `POST /v1/me/machines/{machine_id}/keys/{key_id}:delete` | Signed-in user | List the machines they own, stop or delete one, or remove a key. |
| `POST /v1/me:claimDeviceLogin`, `:approveDeviceLogin`, `:refuseDeviceLogin` | Signed-in user | Read who asks to be [signed in](#signing-in-from-another-device), and allow or refuse it. |
| `GET /v1/me/sessions` | Signed-in user | List their open sessions. |
| `POST /v1/me/sessions/{session_id}:revoke`, `POST /v1/me/sessions:revokeAll` | Signed-in user | End one session, or all of them. |
| `POST /v1/me:setPushToken` | Signed-in user | Set or clear the push token of the calling session. |
| `GET /v1/me/events` | Signed-in user | List the account's security events. |
| `POST /console/mcp` | Operator | The operator's calls as [tools for an AI](#operating-ward-from-an-ai). |
| `POST /v1/apps`, `GET /v1/apps`, `GET /v1/apps/{app_id}` | Operator | Create, list and read apps. On creation, send `"closeSignUp": true` to close sign-up before the app becomes visible. Omit it for the default email sign-up. |
| `POST /v1/apps/{app_id}:rename`, `POST /v1/apps/{app_id}:delete` | Operator | Rename an app, or delete it with everything it has. |
| `POST /v1/apps/{app_id}:setIcon`, `POST /v1/apps/{app_id}:removeIcon` | Operator | Set or remove an app's [icon](#names-and-icons-of-apps). |
| `GET /v1/apps/{app_id}/events` | Operator | List who changed an app's icon, newest first. |
| `POST /v1/apps/{app_id}/users` | Operator | Create a user, such as one moved from another system. |
| `GET /v1/apps/{app_id}/users`, `GET /v1/apps/{app_id}/users/{user_id}` | Operator | List and read an app's users. |
| `POST /v1/apps/{app_id}/users/{user_id}:update` | Operator | Change a user's display name and [picture](#accounts). |
| `POST /v1/apps/{app_id}/users/{user_id}:disable`, `:enable`, `:delete` | Operator | Disable a user, for a time or until they are enabled, enable or delete them. |
| `GET /v1/apps/{app_id}/reportCases`, `GET /v1/apps/{app_id}/reportCases/{case_id}`, `GET` the same with `/reports`, `POST` with `:settle` | Operator | List and read the [reports of users](#reports-of-users), and close them. |
| `POST /v1/apps/{app_id}/users/{user_id}:setPassword` | Operator | Give a user a new password, ending every session. |
| `POST /v1/apps/{app_id}/users/{user_id}:resetFactors` | Operator | Turn off a user's two-factor authentication, remove their passkeys and disconnect their providers. |
| `POST /v1/apps/{app_id}/users/{user_id}/identities`, `GET` the same path | Operator | Connect a moved user to a provider's account, such as their WeChat, and list what a user has. |
| `GET /v1/apps/{app_id}/users/{user_id}/events` | Operator | List a user's security events. |
| `POST /v1/apps/{app_id}:setSignUp` | Operator | Set which identifiers new users sign up with. |
| `POST /v1/apps/{app_id}:setUsernamePolicy` | Operator | Set how often users may change their [username](#accounts), how long one they left is held, which are reserved, and whether accounts without one are given one. |
| `POST /v1/apps/{app_id}:setPasswordPolicy`, `:setAccountRates` | Operator | Set what a new password must be, and how often accounts are signed in to and mailed, for every app with the same `poolId`. See [Sign-in policies](#sign-in-policies). |
| `POST /v1/apps/{app_id}:setSessionPolicy`, `:setCodePolicy`, `:setDeviceLoginLifetime`, `:setTextRate` | Operator | Set how long an app's sessions, codes and approvals last, and how many texts it sends. See [Sign-in policies](#sign-in-policies). |
| `POST /v1/apps/{app_id}:setSignIn` | Operator | Set whether users sign in by password, code or either. |
| `POST /v1/apps/{app_id}:setPasskeys` | Operator | Set the domain of an app's passkeys, or turn them off. |
| `POST /v1/apps/{app_id}:setDeviceLogin` | Operator | Turn [signing in from another device](#signing-in-from-another-device) on or off. |
| `POST /v1/apps/{app_id}:setRedirectURIs` | Operator | Set where ward's login page may send the app's users back. |
| `POST /v1/apps/{app_id}:setIdentityProvider`, `:removeIdentityProvider` | Operator | Offer a provider such as Google or WeChat on the login page, or stop. |
| `POST /v1/apps/{app_id}:setAllowedOrigins` | Operator | Set the browser origins of an app. |
| `POST /v1/apps/{app_id}:setEmailLinks` | Operator | Set the pages that emails link to. |
| `POST /v1/apps/{app_id}:setPictureURL` | Operator | Say where users' [pictures](#accounts) that are keys are served, for OpenID Connect clients. |
| `POST /v1/apps/{app_id}/webhooks` | Operator | Create a webhook of the app's events; returns its secret, once. |
| `GET /v1/apps/{app_id}/webhooks`, `GET /v1/apps/{app_id}/webhooks/{webhook_id}` | Operator | List the app's webhooks, or read one. |
| `PATCH /v1/apps/{app_id}/webhooks/{webhook_id}` | Operator | Change a webhook's URL, event types, description, or turn it off or on. |
| `POST /v1/apps/{app_id}/webhooks/{webhook_id}:rotateSecret` | Operator | Make a new secret; the old one signs too for 24 hours. |
| `DELETE /v1/apps/{app_id}/webhooks/{webhook_id}` | Operator | Delete a webhook and what it has yet to be sent. |
| `POST /v1/apps/{app_id}:setLoginPolicy` | Operator | Set what a sign-in on another device does to the user's other sessions. |
| `GET /v1/apps/{app_id}/mailTemplates` | Operator | List the app's emails as it sends them. |
| `POST /v1/apps/{app_id}/mailTemplates/{name}:set`, `:reset` | Operator | Replace an email's wording, or return to ward's. |
| `POST /v1/apps/{app_id}/secretKeys`, `GET` the same path | Operator | Issue and list secret keys; with `readOnly`, one that [only reads](#calling-ward-from-a-backend). |
| `POST /v1/apps/{app_id}/secretKeys/{key_id}:revoke` | Operator | Revoke a secret key: locally and by invalidation broadcast to peers. |
| `GET /.well-known/jwks.json` | Anyone | The public keys of access tokens. ID tokens have theirs at `/oauth2/jwks.json`. |
| `GET /livez`, `GET /readyz` | Anyone | Liveness, and readiness including the database. |

Errors are `application/problem+json` documents with a gRPC-style `code`. Validation errors list `fieldViolations` in their `details`, one for each bad field; ward's other errors carry an `ErrorInfo` there whose `reason` says what went wrong:

| Status | Reason | Meaning |
|---|---|---|
| 400 | | A field failed validation. Each violation names the field and its own reason, such as `TOO_SHORT`. |
| 400 | `UNKNOWN_APP` | The request names no app, or an unknown one. |
| 400 | `INVALID_TOKEN` | An emailed link is unknown, used or expired. |
| 400 | `INVALID_PASSWORD` | The password that confirms a change to one's own account is wrong. |
| 400 | `USERNAME_RESERVED` | The app's [username policy](#accounts) lets no user choose this username. |
| 400 | `USERNAME_CHANGED_RECENTLY` | The user may not change their username again yet; `nextUsernameChangeTime` in the metadata of the `ErrorInfo` says when. |
| 400 | `EMAIL_CHANGE_UNAVAILABLE` | The app has no page to confirm a new address. |
| 400 | `EMAIL_NOT_VERIFIED` | An account with an unverified email address may not add a phone number, an authenticator or a passkey. |
| 400 | `PHONE_NOT_VERIFIED` | An account with a phone number and nothing verified may not add an authenticator or a passkey. |
| 400 | `INVALID_CODE` | A one-time code is wrong, used, expired or tried too often, or an authenticator or recovery code is wrong or used. |
| 400 | `TWO_FACTOR_UNAVAILABLE`, `TWO_FACTOR_ALREADY_ON`, `TWO_FACTOR_OFF` | ward has no key to keep authenticator secrets with, the account has one already, or it has none. |
| 400 | `SIGN_IN_METHOD_OFF` | The app does not sign in that way. |
| 400 | `NOT_A_MEMBER` | The user is not in the organization. |
| 400 | `INVALID_ENROLLMENT_CODE` | A machine's enrollment code is unknown, used or expired, or its machine is disabled. |
| 400 | `MACHINE_KEY_LIMIT` | The machine has as many keys as it may, 10. |
| 400 | `INVALID_PASSKEY` | The device's answer came too late or twice, does not fit what was asked, or names a passkey that ward does not know. |
| 400 | `INVALID_DEVICE_LOGIN` | The code or secret of a [sign-in from another device](#signing-in-from-another-device) is unknown, expired, used, another app's or another user's, or its approval no longer counts. |
| 400 | `DEVICE_LOGIN_MISMATCH` | The number chosen is not the one the waiting device shows. The sign-in is refused. |
| 400 | `PASSKEY_LIMIT` | The account has as many passkeys as it may. |
| 400 | `IDENTITY_LIMIT` | The account has as many connected providers as it may. |
| 400 | `IDENTITY_REFUSED` | A provider did not confirm who signed in; ward's log says why. |
| 400 | `TEXTS_UNAVAILABLE` | ward has no SMS endpoint to text a code with. |
| 400 | `REAUTHENTICATION_REQUIRED` | An account without a password must have signed in within 10 minutes to make this change. |
| 400 | `PASSWORD_CHANGE_REQUIRED` | The password is [temporary](#the-first-administrator): the user chooses their own on ward's login page first. |
| 400 | `LAST_ADMINISTRATOR` | The change would leave ward without an [administrator](#the-first-administrator). |
| 400 | `CONSOLE_APP` | Administrators sign in to this app, so it cannot be deleted. |
| 401 | `INVALID_LOGIN` | Wrong identifier or password. |
| 401 | `SIGN_IN_EXPIRED` | A sign-in waited too long for its second factor, took too many codes, or the password changed. Sign in again. |
| 401 | `CLIENT_AUTHENTICATION_REQUIRED` | The session was got with a secret key, which refreshing it takes too. |
| 401 | `INVALID_REFRESH_TOKEN` | The refresh token is unknown, used, expired, or its session ended. |
| 401 | `INVALID_ACCESS_TOKEN` | The access token is not ward's or has expired, its session ended, or the account may not be used. |
| 401 | `INVALID_CREDENTIALS` | A method needs a credential that is missing, or the bearer token is not a valid secret key or admin token. |
| 403 | `ACCOUNT_DISABLED` | The password, code, passkey or provider was right, and the account is [disabled](#managing-users-and-apps). The metadata field `enableTime` says until when, if it ends by itself. |
| 403 | `READ_ONLY_KEY` | The secret key [only reads](#calling-ward-from-a-backend), and the method is not one for such keys. |
| 403 | `ORIGIN_NOT_ALLOWED`, `CREDENTIAL_NOT_ALLOWED`, or none | A browser's origin is not one of the app's, it sent a credential that is not a user's access token, or the caller may not use the method. |
| 404 | `APP_NOT_FOUND`, `SECRET_KEY_NOT_FOUND`, `USER_NOT_FOUND`, `SESSION_NOT_FOUND`, `PASSKEY_NOT_FOUND`, `MAIL_TEMPLATE_NOT_FOUND`, `ORGANIZATION_NOT_FOUND`, `IDENTITY_NOT_FOUND`, `IDENTITY_PROVIDER_NOT_FOUND`, `MACHINE_NOT_FOUND`, `MACHINE_KEY_NOT_FOUND` | The request names something that does not exist, or is not the caller's. |
| 409 | `USERNAME_TAKEN` | The username of a sign-up, a new name or a created user has an account, or is [held](#accounts) for whoever left it. |
| 409 | `EMAIL_TAKEN`, `PHONE_TAKEN` | The operator created a user whose address or number has an account. |
| 409 | `PASSKEY_EXISTS` | The device's passkey is registered already. |
| 409 | `IDENTITY_TAKEN` | The provider's account is connected to another user. |
| 409 | `MACHINE_KEY_EXISTS` | The machine has this key already. |
| 409 | `ALREADY_SIGNED_IN` | The app's login policy refuses a second device of the platform. |
| 429 | `RATE_LIMITED` | Too many requests. Try again later. |
| 503 | `IDENTITY_PROVIDER_UNAVAILABLE` | A provider cannot be reached, or its discovery document cannot be used. |

ward limits each client address to 60 requests a minute after a burst of 30, or each verified subject instead for access-token calls including /v1/me and userinfo; sign-in attempts to 10 an hour per account, mail and codes to 3 in 36 minutes per address or number, entries of codes to 10 a day per address or number, and of second factors to 20 a day per account. [Texts](#signing-in-with-codes) have limits of their own. The limits per account are counted in the database, or in [Redis](#configuration), so they hold however many instances run; each instance counts client addresses on its own.

## Configuration

ward reads its configuration from up to three sources, each overriding the one before: the Consul key that `WARD_CONSUL_KEY` names, at `WARD_CONSUL_ADDR` with `WARD_CONSUL_TOKEN`; the TOML file that `-config` or `WARD_CONFIG` names; and `WARD_` variables, named after the keys, such as `WARD_DATABASE_URL` for `database.url` or `WARD_NATS_URL`. A secret may come from the file its `_FILE` variable names, such as `WARD_ADMIN_TOKEN_FILE`, and `${NAME}` in the file or the Consul key is replaced by the variable's value; write `$${` for a literal `${`. `webhooks` comes from the file or Consul alone. [`deploy/ward.toml`](deploy/ward.toml) lists every setting with its default and an explanation, and `ward -h` lists them with their variables. An unknown key, such as a misspelling, stops ward at startup, as does an invalid value or a missing required setting; ward reports every problem at once, naming each by its key.

ward reloads its configuration on `SIGHUP` and whenever the Consul key changes. `admin_token` and `webhooks` take effect at once, for the calls and events that follow; a change to any other setting is logged as waiting for a restart, and an invalid configuration is logged and leaves the current one in place.

`ward check -config ward.toml` validates the configuration without starting ward; run it before you replace ward or restart it. It reads the same sources, and after the settings themselves looks at what else a start would trip over: the signing keys, ward's certificate, key and authorities under `[identity]`, the NATS credentials file, the listen addresses, and the URLs of the database and the other servers. It prints `configuration ok`, or every problem it finds with exit status 2. It changes nothing and contacts nothing but the Consul key, when the configuration comes from there.

So a configuration that passes can still fail to start or to work, for what only the machine or a server could tell: whether a server answers and takes the credentials, whether the database needs an upgrade or knows every parameter in its URL, which a misspelled one such as `sslmod` makes PostgreSQL refuse; whether another program has the port, whether the machine has the IP address that a listener names, and what address a host name stands for.

Problems name the setting, and quote neither a URL nor a key or password, also where one lacks its quotation marks.

A setting that cannot be read, such as an unknown key, is reported before the rest is looked at: check again once it is fixed.

```toml
issuer = "https://auth.example.com"

[database]
url = "postgres://ward@db.internal:5432/ward"
password = "secret"

[http]
trusted_proxies = ["10.0.0.0/8"]

[tokens]
signing_keys = '''
-----BEGIN PRIVATE KEY-----
...
-----END PRIVATE KEY-----
'''

[smtp]
addr = "smtp.example.com:587"
username = "ward"
password = "secret"
from = "Ward <no-reply@example.com>"

[telemetry]
otlp_endpoint = "otel-collector:4317"
```

The file may hold ward's secrets, as before, so make it readable by ward's user alone; or keep them in variables or `_FILE`s. ward never logs their values.

| Setting | Default | Meaning |
|---|---|---|
| `issuer` | Required | ward's public URL, such as `https://auth.example.com`. Tokens carry it as `iss`, and the [login page](#signing-in-at-ward) takes forms from its origin alone. |
| `look_domain` | Empty | The domain above ward and Deck, such as `example.com` for `auth.example.com` and `deck.example.com`. The [login page](#signing-in-at-ward) and Deck with the same `look_domain` then share the language and the light or dark scheme that a user picks, in the cookies `luminyra_language` and `luminyra_theme` of that domain, which hold nothing else. Empty shares neither. |
| `admin_token` | Empty | The operator's bearer token, at least 32 characters. Empty turns the admin API off. Secret. |
| `beacon_url`, `beacon_tokens` | Empty | Beacon's internal origin, and a JSON object of the invitation key of each app ID, for [invitation-only registration](#invitation-only-registration). The keys are secret. |
| `console.app` | Empty | The ID of the app whose users may be operators, for the [web console](#the-web-console). Empty is the app that [`ward bootstrap`](#the-first-administrator) creates; until it exists, only the admin token gets in. |
| `console.roles` | `ward.admin` | The roles of that app that make a user an operator. |
| `database.url` | Required | PostgreSQL connection URL, such as `postgres://ward@db:5432/ward`. Secret. |
| `database.password` | Empty | The database password, added to the URL. Secret. |
| `database.max_open_conns`, `max_idle_conns`, `conn_max_lifetime`, `conn_max_idle_time` | `20`, `10`, `30m`, none | Connection pool size and reuse. |
| `http.addr`, `grpc.addr` | `:8080`, `:9090` | Listen addresses. |
| `redis.url` | Empty | A Redis, or a server that speaks its protocol such as Valkey, that counts the limits instances share in place of the database, such as `redis://:password@redis:6379/0`, or `rediss://` for TLS. ward keeps nothing else there. Empty counts in the database. Secret. |
| `redis.prefix` | `ward:` | Start of every key ward writes to Redis, which keeps deployments that share one apart. |
| `http.trusted_proxies` | Empty | CIDRs of reverse proxies whose `X-Forwarded-For` ward believes. |
| `tokens.signing_keys` | Required | PEM PKCS #8 private keys, as a multi-line string ('''...'''): P-256, Ed25519, or RSA of 2048 bits or more. The first signs. The keys of ID tokens are derived from them. Secret. |
| `tokens.access_ttl` | `15m` | Access token lifetime, at most `24h`. |
| `tokens.refresh_ttl` | `720h` | How long an unused session stays signed in, in an app that [sets no times](#sign-in-policies). |
| `tokens.session_ttl` | `2160h` | The longest a session lasts, however often it is refreshed, in an app that [sets no times](#sign-in-policies). |
| `tokens.refresh_reuse_grace` | `10s` | How long a replaced refresh token still works, at most `1m`. `0` ends the session on any reuse. |
| `smtp.addr`, `smtp.from` | Required | Mail server `host:port`, and the sender, such as `Ward <no-reply@example.com>`. |
| `smtp.security` | `starttls` | `starttls`, `tls` for implicit TLS, or `none` for a local relay only. |
| `smtp.username`, `smtp.password` | Empty | SMTP login. The password is secret. |
| `smtp.timeout` | `30s` | Time allowed for one delivery. |
| `smtp.local_name` | The host name | The name ward gives in `EHLO`. In a container the host name is the container ID; set a name that resolves to the sending address if the server checks it. |
| `rate_limits.client_ip` | `60/1m burst=30` | Calls per end-user address, an IPv6 address counting by its /64, written `rate/period burst=n`. RPCs with verified access tokens (including /v1/me) and userinfo count per subject. Session lookups use a separate per-subject bucket at the same rate. Invalid credentials and uncached app or backend-key lookups count by connecting address after trusted proxy handling. Cached positive backend keys skip the lookup. Operators, known by their last call, count against neither. Only denied non-preflight origins count against a separate address bucket. |
| `rate_limits.login.per_source`, `per_account` | `10/1h burst=10`, `50/1h burst=50` | For pools that [set no limits](#sign-in-policies). Sign-in attempts per account from one client address, and from all of them, counting the passwords a signed-in user enters to change or delete their account. A source stopped by `per_source` spends nothing more of `per_account`, so the owner signing in from elsewhere is locked out only when several sources join in. Calls with no client address count against `per_account` alone. These and the mail limits are counted in the database, or in Redis, as `burst` calls in the time the burst takes to come back, `burst` over `rate` periods: `5/1h burst=3` is 3 calls in any 36 minutes, estimated from the counts of two fixed windows, and a spent burst comes back whole a window later. While it cannot be reached, each instance counts them on its own and logs a warning. |
| `rate_limits.mail.per_source`, `per_account` | `5/1h burst=3`, `10/1h burst=6` | For pools that [set no limits](#sign-in-policies). Emails and codes per address or number, requested from one client address, and from all of them. |
| `rate_limits.codes.per_source`, `per_account`, `per_address` | `10/24h burst=10`, `30/24h burst=30`, `300/24h burst=300` | Entries of one-time codes, right or wrong: per address or number from one client address and from all of them, and from one client address for whatever numbers. |
| `rate_limits.factors.per_source`, `per_account`, `per_address` | `20/24h burst=20`, `30/24h burst=30`, `300/24h burst=300` | Entries of second factors, right or wrong: per account and password from one client address and from all of them, and from one client address for whatever accounts. |
| `rate_limits.device_logins.per_address`, `polls` | `600/1h burst=200`, `600/1m burst=120` | [Sign-ins from another device](#signing-in-from-another-device) begun from one client address, and the calls that ask how one stands. The latter have a budget of their own on each instance, and spend nothing of `client_ip`. |
| `rate_limits.texts.per_source`, `per_app` | `10/1h burst=5`, `600/1h burst=300` | Texts caused by one client address or signed-in user, and texts of one app that [sets no limit](#sign-in-policies). |
| `mail.transport` | `smtp` | `smtp` sends mail through the server above, `bell` hands it to [bell](#mail-through-bell). |
| `mail.bell.url`, `mail.bell.secret` | Empty | bell's endpoint for ward's mail, https or http on a private network, and the `whsec_` secret that signs requests to it. Required with `bell`, and otherwise not checked. The secret is secret. |
| `sms.enabled` | `false` | Text codes through `sms.url`. Off, no text is sent and `sms.url` and `sms.secret` are not checked. |
| `sms.url` | Empty | Your endpoint that texts codes: https, or http on a private network. Required when enabled. |
| `sms.secret` | Empty | The `whsec_` secret, of at least 16 bytes, that signs requests to `sms.url`, required when enabled. Secret. |
| `rate_limits.max_keys` | `100000` | Client addresses each instance remembers. |
| `rate_limits.machine_tokens` | `120/1h burst=30` | Token requests of one [machine](#machines), whatever key it signs with, counted once its assertion is verified; before that they count against `client_ip`. |
| `rate_limits.service_lookups` | `1200/1m burst=200` | How often one platform service, known by its service identity (`[identity]`), may ask `/v1/authz/` about one caller. Coffer asks on every use of a credential, so these lookups have a budget of their own and spend nothing of `client_ip`. Calls to that API without a service identity count against `client_ip`. |
| `rate_limits.client_registrations` | `30/1h burst=30` | [MCP clients](#mcp-clients) registered from one client address. |
| `mcp.resources` | None | The MCP servers that [clients sign in to](#mcp-clients), each with `url`, https or http on a loopback address, and `app`, the ID of the app whose tokens it takes, empty for the console's. From the file or Consul alone. Without any, no client may register. |
| `mcp.redirect_uris` | Empty | The https redirect URIs that MCP clients on the web may register, each exactly. Loopback addresses need no entry. |
| `machines.token_ttl` | `15m` | Lifetime of a machine's access token, `1m` to `24h`. Machines get no refresh token. |
| `machines.enrollment_ttl` | `1h` | How long a machine's enrollment code works, `1m` to `168h`. |
| `authz.enabled` | `false` | Whether Coffer and Atoll may [look principals up](#principal-lookups-for-coffer-and-atoll) at `/v1/authz/`. Off, it answers 404 with the reason `AUTHZ_DISABLED`. |
| `auth_cache.ttl`, `secret_key_ttl`, `capacity` | `30s`, `5s`, `10000` | How long apps and origin checks, and secret keys, are reused to identify callers, and how many entries each cache holds, unknown ones included. Broadcasts invalidate peers after changes. A missed message can leave a revoked key usable for up to `secret_key_ttl`. |
| `factors.encryption_keys` | Empty | Keys of 32 bytes in base64, separated by spaces, that encrypt authenticator secrets: the first encrypts, any decrypts. Empty lets no one turn one on; those who have one are still asked, and can give only a recovery code. Secret. |
| `events.retention` | `2160h` | How long the security events of users and machines, the changes to the icons of apps and the settled reports of users are kept. |
| `wechat.open_url`, `wechat.api_url` | Empty | Where browsers sign in with [WeChat](#wechat), and the API ward trades their codes at; empty are WeChat's own, `https://open.weixin.qq.com` and `https://api.weixin.qq.com`. Set them only to a fake of WeChat. |
| `wechat.timeout` | `5s` | Time allowed for each call to WeChat's API. |
| `passwords.breach_check_url` | Empty | A range API that new passwords are checked with, such as `https://api.pwnedpasswords.com/range`. Empty checks nothing. |
| `log.level`, `log.format` | `info`, `json` | `debug`, `info`, `warn` or `error`; `json` or `text`. |
| `access_log` | `true` | Log every request. `false` logs only those ward fails to serve. |
| `internal.addr` | `:9100` | Listen address of `/metrics`, `/livez` and `/readyz`, which ask for no credentials: keep it private. |
| `internal.disabled` | `false` | Serve no internal listener, and keep no metrics for Prometheus. |
| `telemetry.otlp_endpoint` | Empty | OTLP/gRPC collector `host:port`. Empty exports nothing. |
| `telemetry.otlp_insecure` | `false` | Send to the collector without TLS. |
| `telemetry.trace_sample_ratio`, `metric_interval` | `1`, `30s` | Share of new traces recorded, and how often metrics are exported. |
| `telemetry.otlp_logs` | `false` | Also send log records to the collector, linked to their traces. Needs `otlp_endpoint`. |
| `nats.url` | Empty | NATS server URL, such as `nats://nats:4222`, that [events](#events-over-nats) are published to. Empty publishes none. |
| `nats.creds_file` | Empty | A NATS credentials file, for a server that asks for one. |
| `nats.stream`, `subject_prefix`, `max_age` | `WARD_EVENTS`, `ward.events`, `168h` | The stream of the events, created when missing; the start of each subject; how long a stream ward creates keeps them. |
| `webhooks` | None | The operator's webhooks, each with `name` (unique, of `a-z`, `0-9`, `_` and `-`), `url`, `secrets` (`whsec_` secrets, the first new; each signs), `apps` (app IDs; none for every app), `event_types` (as an app's webhook takes them) and `enabled` (default `false`; one not enabled is posted nothing and not checked). Applied at once on reload. Secret: `secrets`. |

## Operating ward

[`deploy/compose.yaml`](deploy/compose.yaml) runs ward, PostgreSQL 18, Redis and NATS, with ward configured by `deploy/ward.local.toml` and PostgreSQL's password in `deploy/postgres-password`. For production, copy [`deploy/ward.toml`](deploy/ward.toml) to `ward.local.toml` and fill it in: `issuer`, `admin_token`, `database.password`, `tokens.signing_keys`, `smtp` and, for two-factor authentication, `factors.encryption_keys`. Write the same database password to `postgres-password`, or point `database.url` at your own PostgreSQL. `redis.url` names the Redis that Compose runs, which has no password and no published port: point it at your own, or empty it to count rate limits in PostgreSQL. `nats.url` names its NATS likewise: point it at your own, or empty it to publish no event to NATS. ward runs as user 65532, so make that user the owner of the configuration instead of widening its permissions:

```sh
sudo chown 65532 ward.local.toml && chmod 400 ward.local.toml
```

Put ward behind a TLS-terminating reverse proxy on a subdomain of your apps' site, and list the proxy in `http.trusted_proxies`. ward applies its database migrations at startup, and every hour ends the sessions that expired, telling of each, and deletes expired sessions, link tokens, one-time and authorization codes, waiting sign-ins, rate limit counts and old events. Every call gets a deadline of 10 seconds unless the caller asks for less.

**Schema.** ward applies migrations at startup. A released migration is frozen, comments included: ward refuses a database that applied another version of it. Every change of the schema is a new file, whatever the header of `0001_init.sql` says. For a v0.27.0 database, stop ward, take a backup and follow the v0.28.0 upgrade in the [changelog](CHANGELOG.md) before starting ward. That upgrade removes delegations. Recreate the grants in coffer.

**Restoring a backup.** Whoever registered after the backup is unknown to the restored ward, as if they had been deleted. So do not run the `user delete … -yes` commands of the services that keep data of ward's users before you compared whom they list: see [Users deleted unheard](sdk/go/README.md#users-deleted-unheard).

**Redis.** ward needs none: PostgreSQL counts the rate limits that instances share. Every sign-in attempt, code and message then writes a row, so give ward a Redis through `redis.url` when that traffic weighs on the database. Only the counts move there, each expiring by itself; accounts and sessions stay in PostgreSQL. ward starts and stays ready without Redis: while it does not answer, each instance counts on its own, admitting up to the number of instances times each limit, and logs a warning.

**Service discovery.** With `discovery.enabled` and `discovery.address`, such as `ward:9090`, ward registers its gRPC listener in Consul through [disc](https://github.com/luminyra/disc) while it is ready, renewing a TTL check, and withdraws it before it drains. bell, lark and weir then set `ward.address = "disc:///ward"` and balance their calls over the instances that pass their checks; quay finds ward the same way with `discovery = { discoverer = "consul", service = "ward" }`. With `http.announce`, such as `ward:8080`, it also registers its HTTP listener as `ward-http`, which coffer, atoll and the gateway reach as `disc:///ward-http`.

**Service identity.** With `[identity]`, ward is one of the platform's services in the sense of [seal/workload](https://github.com/luminyra/seal/tree/main/workload): both listeners serve mutual TLS with its certificate, `spiffe://<trust_domain>/ward`, and ask callers for theirs, and with `identity.tokens` it also learns the calling service from a service token in `Service-Authorization` (gRPC `service-authorization`), apart from the app or user in `Authorization`. ward also issues those tokens: each `[[services.accounts]]` entry lets a service trade its name and secret, of which ward keeps only the SHA-256, for a short-lived token by the client credentials grant of `/oauth2/token`, with `audience` set to the service it will call:

```sh
curl -u coffer:$SECRET https://ward:8080/oauth2/token \
  -d grant_type=client_credentials -d audience=ward
```

The token is an RFC 9068 access token signed with ward's access token keys: its `sub` is the service's SPIFFE ID, its `aud` the service called and its `client_id` the service's name. Its audience is never an app's ID, so a service token never passes for a user's, nor a user's for a service's.

**Metrics and probes.** The internal listener, `internal.addr`, serves Prometheus metrics at `/metrics`, among them the durations of HTTP requests, RPCs and SQL statements; the caches of apps, secret keys, origins, rejected tokens and icons (`cache_requests_total` by `cache_name` and `cache_result`, with `cache_entries` and `cache_evictions_total`); each rate limit's decisions (`resil_calls_total` with `resil_policy` such as `login/source`, `resil_outcome` and `resil_reason`) and counter store failures (`resil_store_errors_total`); and the Go runtime (`go_*`); and the probes at `/livez` and `/readyz`, which answer while migrations run: live, and not yet ready. The public listener serves the probes too, once ward has started. Neither asks for credentials, so keep the internal port inside your network.

**The encryption keys.** Back up `factors.encryption_keys` apart from the database: without the key that sealed a secret, its user can sign in by recovery code only, until the operator resets their factor. To rotate:

1. Append the new key to `factors.encryption_keys` and restart every instance, so that all can open what it seals.
2. Move it to the front and restart. It now seals: new secrets, and each old one when its user next signs in with their authenticator.
3. Remove the old key once nothing is under it. Each secret begins with the first four bytes of its key's SHA-256, so this counts those still under another key than the new one:

   ```sql
   SELECT count(*) FROM totp_factors
   WHERE substring(secret FROM 1 FOR 4) <> substring(sha256(decode('<new key>', 'base64')) FROM 1 FOR 4);
   ```

**Logs, traces and metrics.** ward logs JSON to standard output: one record when it starts, with its configuration and the secrets masked; one per HTTP request, except health checks; one per webhook delivered, with its ID and the webhook it went to, and a warning per attempt refused; one per RPC call, named `rpc call`, with its method, status code and duration, logged at `debug` when it succeeds, `info` when the caller made a mistake, `warn` when it ran out of time and `error` for a fault in ward; one per command an RPC runs, such as `machines.CreateMachine`, named `command succeeded` or `command failed`, with its `operation` and duration, at the same levels; and one per email delivered, with its outbox ID and subject but not its recipient, or named `mail handed to bell` with its outbox ID and template. Every record logged during a request carries its `trace_id` and `span_id`, and the calling app's `app.id`, so one search finds everything a request did; an email's or webhook's record carries the trace of the request that caused it. A request's record logs the client's address as found through `http.trusted_proxies`, and durations are written as text, such as `1.5ms`. A 4xx response, such as a wrong password, logs at `info`, since it is the service working; only 5xx responses log at `error`. Values under keys such as `password`, `token` and `secret` are masked even if they reach a log call by mistake, as are `id_token_hint` and `login_hint` in a request's query. With `access_log: false`, the records of requests and calls are written only when they warn or fail. Set `telemetry.otlp_endpoint` to send traces and metrics to an OpenTelemetry collector, and `telemetry.otlp_logs` to send the log records too. A request's trace covers the HTTP request, the RPC it becomes, the command it runs, each SQL statement, and the email or webhook it causes, including its delivery after the request.

**Rotating the signing key.** ward reads its keys at startup, and only the first key signs. To rotate without rejecting valid tokens:

1. Append a new key to `tokens.signing_keys` and restart ward. The JWKS now publishes it.
2. Once verifiers have refreshed their cached JWKS, move the new key to the front and restart. It now signs.
3. After the access token lifetime has passed, remove the old key and restart.

## Development

ward needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself. A standalone checkout builds once the Luminyra module versions that ward requires are released.

```sh
make dev          # Run ward, PostgreSQL, Redis, NATS and Mailpit with Compose
make run          # Run ward from source with deploy/ward.local.toml, or CONFIG=<file>
make check        # Formatting, vet, unit tests and coverage of the server and sdk, at least 90%
make integration  # Integration and end-to-end tests against PostgreSQL, Redis and NATS in Docker
make lint         # golangci-lint with .golangci.yml; needs golangci-lint v2, and is not part of check
make generate     # Regenerate the Go code under api/gen from api/proto
make image        # Build the ward:dev image
make help         # Every target
```

The code is organized by layer, with each layer split by what it serves: apps, end users' accounts and their sessions:

```text
api                        the contract, a module of its own: gRPC services with their HTTP bindings and access rules, and the generated Go
authz                      the principal lookups of coffer and atoll, client and server, a module of its own that depends on seal alone
event                      the events of webhooks and NATS, a module of its own that depends on dove/envelope alone
sdk                        what a Go backend uses ward with, a module of its own
cmd/ward                   the program
cmd/wechat-fake            a fake of WeChat's sign-in, for development and tests
internal/domain            aggregates, value objects, domain events and repository interfaces
internal/application       use cases in apps, accounts, access, clients, machines and sessions, declaring what they need from adapters; usecase holds what they share
internal/adapter           requests going out: PostgreSQL repositories and migrations, the repositories that raise domain events, Argon2id, mail staged in an outbox, webhooks and texts staged in hail's queues, access tokens, OpenID Providers and WeChat
internal/port              requests coming in: gRPC servers, authentication, and the HTTP gateway's cross-origin policy and cookies
internal/ward              configuration and its reloads, wiring with ioc, and the logger
pkg/clock, pkg/page        the clock, and lists cut into pages
test/e2e                   end-to-end tests over HTTP and gRPC
```

ward is assembled as every Luminyra service is, which is the standard to follow: [ioc](https://github.com/luminyra/ioc) builds each part once from its providers in `internal/ward`, and closes them in reverse order; [srv](https://github.com/luminyra/srv) runs the lifecycle, with migrations as a hook, the relays, dispatchers, housekeeping and configuration reloads as workers or endpoints, and the servers last, and ties readiness to the database. [conf](https://github.com/luminyra/conf) reads and reloads the configuration. Add a part as a provider and, if it runs, as a component of `srv`, rather than start goroutines of its own.

The application layer is built on [writ](https://github.com/luminyra/writ). The changes that the operator and apps' backends make, to apps, users, organizations, roles and machines, are writ commands, one file each: an input, validated before any I/O where it can be, and a handler. Each service builds its commands once, in the same layers, outermost first: an OpenTelemetry span and duration (`writ.call.duration`, by `writ.operation`), a log line, at `debug` on success, `info` for a caller's mistake and `error` for a fault, `writ.Validate`, and a transaction. The facade methods the gRPC servers call run them, so the API is the same. Reads call the repositories directly. Sign-ins, token refreshes and what users do with their own accounts stay plain methods: they hash passwords, count rate limits and check codes outside their transactions on purpose, and run one or more transactions of their own.

Domain events carry what other services hear of. The repositories in `internal/adapter/changes`, through which every change to a user, a machine, a session's end, a session's push tokens or a report of a user goes, raise `user.Changed`, `machine.Changed`, `session.Ended`, `session.PushTokensChanged`, `report.Created` and `report.Settled`. A unit of work, `usecase.Unit`, is the transaction of a command, or of any use case: `writsql.CommitTo` with the unit's `writsql.Sink`, which, before the transaction commits, maps the events raised in it with `webhook.Mapper` and stages the messages together, through the publisher that writes the webhook queue and the NATS event outbox, in the same transaction. An event raised outside a unit is staged at once, in the transaction of the change. The webhooks and NATS messages are the same as ever: subjects, bodies, headers, keys and IDs.

ward does not use writ's versioned aggregates: every change locks the rows it reads (`SELECT … FOR UPDATE`) in the transaction that writes them, and no update spans two requests, so there is no lost update for a version to catch. Its sink is its own rather than `writsql.Outbox`: one mapping of each event feeds both the webhook queue and the NATS outbox, through one publisher that oteldove traces, so that every copy of an event has the same ID, which receivers use to drop repeats; an outbox sink of its own would map the event again, with another ID, and set the message's time from the event.

Each module is checked on its own with `GOWORK=off`, against the released versions of what it requires, as CI does: `GOWORK=off make check`.

## Authentication cache across replicas

After app changes, origin changes and key revocation, ward invalidates local entries and publishes through Core NATS when `nats.url` is set, otherwise through Redis Pub/Sub when `redis.url` is set. Configure the same backend on every replica. Allow publish and subscribe on `memo.invalidate.<nats.subject_prefix>.ward.*` or `memo:invalidate:<redis.prefix>ward.*`. Defaults are `memo.invalidate.ward.events.ward.*` and `memo:invalidate:ward:ward.*` (Redis prefix `ward:`). Update broker permissions before rolling out. Mixed versions rely on local TTLs. Redis subscriptions start in the background and clear cached entries on acknowledgement. Keys are identified by digest. No secret or app data is shared. Rotate by issuing a replacement before revoking the old key.

Delivery is asynchronous. Without either broker, or if delivery fails, local TTLs bound reuse. Reconnect clears local entries. App edits also clear secret-key snapshots, and preflight checks require a full origin reset. Rejected tokens stay local because clock skew can cause one instance to reject a newly valid token and propagating that decision would affect every replica.

## Principal lookups for Coffer and Atoll

A service that keeps its own permissions asks ward who holds an access token, and what is true of that principal and others now, at `POST /v1/authz/principals`. Coffer and Atoll do; what anyone may do with a credential or a sandbox is theirs to decide. Set `authz.enabled` to serve it, whichever of the two you deploy. Ward calls neither of them. While it is off, every request under `/v1/authz/` is answered with a 404 whose problem has the reason `AUTHZ_DISABLED`, and the Go client returns `authz.ErrDisabled`.

**Who may ask.** With `[identity]`, only coffer and atoll, by their certificates or service tokens: another service gets a 403, and a caller without one a 401. Without `[identity]` ward cannot tell services apart, so whoever reaches its HTTP listener with an access token that is good may ask what that token's holder may know. Have the gateway in front of ward refuse `/v1/authz/` then: Coffer and Atoll reach ward inside the network, and no browser or app needs it. Either way the request carries the token of the user or [machine](#machines) that is asked for, and is answered for that one alone.

**What it answers.** The request is `{"principals": ["<id>", …]}`, at most 16. The answer has the caller and those of the principals it may know of, read from the database at that moment: `id`, `kind` (`user` or `machine`), `name`, `app_id`, `organization_id`, `active`, `roles`, `organization_roles`, and `agent`, `manager` and `builder`, which the roles decide; for a machine also `machine_kind`, `owner_id` and `owner_active`. A caller in an organization may ask about its members and machines; one in none about itself, its owner and the machines the same user owns outside organizations. Any other ID, such as one of another app, is left out of the answer, so it cannot be told from one that does not exist.

**Which tokens pass.** A user's, while its session is open and in the organization the token names, and the user may sign in. A machine's, until the machine is disabled or deleted, moves to another organization, loses the key the token was issued for, or its owner may no longer sign in, although services that only verify the token accept it until it expires.

**The roles.** `agent` is a user with the application role `agent`, for an account that is a workload, and every machine. `manager` is a user who is not an agent and has `credential_admin` in the current organization, or acts for none. `builder` has `sandbox_builder` in the application and, when acting for an organization, in that organization too. A machine is never a manager, whatever its roles.

The API answers 400 for a malformed request, 401 for a missing, invalid or ended session, 403 for a user or machine that may not act, 429 for a caller over its lookup budget, and 503 when it cannot tell, logging the cause at error level. The Go client, [authz](authz), returns `authz.ErrRateLimited` for a 429; it and `authz.ErrDisabled` match `authz.ErrUnavailable` too. Consumers must ask on every request that matters and stop on any error. See the [example](authz/example_test.go).

## License

[MIT](LICENSE)
