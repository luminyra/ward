# Changelog

All notable changes to this project are documented in this file. The format
is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `/console/mcp` serves what Deck does at ward as MCP tools, for an AI that an operator signed in: see [Operating ward from an AI](README.md#operating-ward-from-an-ai). Each call goes through the API as one of Deck's does, with the operator's own rights, and is recorded as theirs with a User-Agent that starts with `mcp`.
- MCP clients, such as Claude Code, sign users in to an MCP server by themselves, with the tokens of an app: see [MCP clients](README.md#mcp-clients). Name the server in `mcp.resources`; without one, as by default, none of it is served.
  - `POST /oauth2/register` registers a public client (RFC 7591), and `registration_endpoint` names it in the metadata, which is then at `/.well-known/oauth-authorization-server` too (RFC 8414). `rate_limits.client_registrations` limits it, and registrations that are not used expire.
  - Redirect URIs are on loopback addresses, or listed in `mcp.redirect_uris`.
  - The authorization request needs a configured `resource` (RFC 8707), and the user is asked every time. Codes and refresh tokens work for that client and resource alone.
  - A user who is in organizations picks the one that the client works for, or none, which its tokens then say.
  - The session is the client's own: it is listed by the client's name, signing the browser out leaves it open, and `max_sessions` counts it apart from the app's own.
- Migration `0010_oauth_clients` adds the table `oauth_clients`, and `client_id` and `resource` to `sessions` and `auth_codes`. Set no `mcp.resources` until every instance runs this version: an earlier one does not tell a client's session from the app's.
- Migration `0011_code_organizations` adds `organization_id` to `auth_codes`, for that pick.
- ward's pages send `X-Frame-Options: DENY` besides their `Content-Security-Policy`.

### Dependencies

- Requires `dock v0.3.2-0.20270102174245-3353e4b0f7b3`, for the tools of `/console/mcp`.

## [0.40.0] - 2027-01-01

Released as `v0.40.0`.

### Added

- `given_prefix` in `AppService.SetUsernamePolicy` and `App.username_policy` gives every account made without a username one, of the prefix and eight random letters and digits. Its user may change it at once, whatever the `change_interval`. Accounts made before get theirs within some ten minutes, each with a `user.updated` event. Empty, as by default, gives none. WeChat sign-ups get such a username instead of a `wx_` one.
- Migration `0009_given_usernames` adds the column for it to `apps`. Set no prefix until every instance runs this version.

### Dependencies

- Requires `ward/api v0.17.0`.

## [api 0.17.0] - 2027-01-01

Released as `api/v0.17.0`.

### Added

- [`api`](https://github.com/luminyra/ward/compare/api/v0.16.1...api/v0.17.0): `given_prefix` in `SetUsernamePolicyRequest` and `UsernamePolicy`, which ward takes from `v0.40.0`.

## [0.39.0] - 2027-01-01

Released as `v0.39.0`.

### Changed

- A sign-in to a disabled account fails with 403 `ACCOUNT_DISABLED` once the password, code, passkey or provider was right, instead of `INVALID_LOGIN`, `INVALID_CODE` or `INVALID_PASSKEY`. Its metadata field `enableTime` says until when, if the disabling ends by itself. A wrong password still gets `INVALID_LOGIN`, which tells nothing of the account.
- A disabled account is sent the code it asks to sign in with, so that its owner learns of this.

### Dependencies

- Requires `ward/api v0.16.1`.

## [api 0.16.1] - 2027-01-01

Released as `api/v0.16.1`.

### Changed

- [`api`](https://github.com/luminyra/ward/compare/api/v0.16.0...api/v0.16.1): The comments of `SessionService` say how a sign-in to a disabled account fails from `v0.39.0`. The messages are the same.

## [0.38.0] - 2027-01-01

Released as `v0.38.0`.

### Added

- Policies that operators set while ward runs, within fixed bounds. What is not set stays as the configuration says:
  - `AppService.SetPasswordPolicy`: the least length of a new password, and whether passwords known from data breaches are refused, for every app with the same `pool_id`.
  - `SetAccountRates`: how often an account is signed in to and mailed, for the same apps.
  - `SetSessionPolicy`: how long an app's sessions last unused and at most. A shorter lifetime holds for open sessions from their next refresh.
  - `SetCodePolicy`, `SetDeviceLoginLifetime` and `SetTextRate`: how long one-time codes work and for how many tries, how long a sign-in waits for another device, and how many texts an app sends.
- `App` shows them in `password_policy`, `account_rates`, `session_policy`, `code_policy`, `device_login_lifetime` and `text_rate`.
- `UserService.GetAccountRules` (`GET /v1/accountRules`) tells anyone who names an app how long its passwords are, how its users sign in and who may sign up.
- Migration `0008_sign_in_policies` adds the columns for them to `apps`. Set no policy until every instance runs this version.

### Changed

- A new password needs at least 10 characters instead of 12 in a pool that sets no policy. Existing passwords are not affected.
- A text that still waits for its endpoint when its code expires is given up without a last attempt.

### Dependencies

- Requires `ward/api v0.16.0`.

## [sdk/kotlin 0.6.0, sdk/swift 0.5.0, sdk/typescript 0.6.0] - 2027-01-01

Released as `sdk/kotlin/v0.6.0`, `sdk/swift/v0.5.0` and `sdk/typescript/v0.6.0`.

### Added

- clients: `getAccountRules`, which needs ward v0.38.0.

## [api 0.16.0] - 2027-01-01

Released as `api/v0.16.0`.

### Added

- [`api`](https://github.com/luminyra/ward/compare/api/v0.15.0...api/v0.16.0): `AppService.SetPasswordPolicy`, `SetAccountRates`, `SetSessionPolicy`, `SetCodePolicy`, `SetDeviceLoginLifetime` and `SetTextRate`, with their fields of `App`, and `UserService.GetAccountRules`. Servers before `v0.38.0` do not know them.

## [sdk/typescript 0.5.1] - 2027-01-01

Released as `sdk/typescript/v0.5.1`.

### Fixed

- clients: The TypeScript client of 0.5.0 never reached npm. This is the same client.

## [0.37.0] - 2027-01-01

Released as `v0.37.0`.

### Added

- Reports of users: an app's backend passes on that one of its users reported another with `UserService.ReportUser` (`POST /v1/users/{user_id}:report`). The operator finds them, grouped into a case for each user, with `UserAdminService.ListReportCases`, `GetReportCase` and `ListCaseReports` under `/v1/apps/{app_id}/reportCases`, and closes a case with `SettleReportCase`. Settled cases are kept for `events.retention`.
- `UserAdminService.DisableUser` takes a `reason` and an `end_time`, at which ward enables the user again by itself, within a minute or so. `User` has `disable_reason` and `disable_end_time`, and so do the events of users, as `disableReason` and `disableEndTime`.
- The errors `REPORT_CASE_NOT_FOUND` and `REPORT_CASE_SETTLED`.
- Migration `0007_reports` adds `users.disabled_reason` and `users.disabled_until` and the tables `report_cases` and `user_reports`.
- The events `report.created` and `report.settled`. A webhook that takes every type gets them too.

### Dependencies

- Requires ward api 0.15.0, event 0.7.0 and sdk/go 0.2.0.

## [sdk/kotlin 0.5.0, sdk/swift 0.4.0, sdk/typescript 0.5.0] - 2027-01-01

Released as `sdk/kotlin/v0.5.0`, `sdk/swift/v0.4.0` and `sdk/typescript/v0.5.0`.

### Added

- clients: `User` has `disableReason` and `disableEndTime`, which ward v0.37.0 sends.

## [sdk/go 0.2.0] - 2027-01-01

Released as `sdk/go/v0.2.0`.

### Added

- sdk: `Events.ReportCreated` and `Events.ReportSettled`. Servers before `v0.37.0` do not send them.

### Dependencies

- sdk: ward api 0.15.0 and event 0.7.0.

## [api 0.15.0, event 0.7.0] - 2027-01-01

Released as `api/v0.15.0` and `event/v0.7.0`.

### Added

- api: `UserService.ReportUser`, `UserAdminService.ListReportCases`, `GetReportCase`, `ListCaseReports` and `SettleReportCase`, `reason` and `end_time` of `DisableUserRequest`, and `User.disable_reason` and `disable_end_time`. Servers before `v0.37.0` do not know them, and disable a user until they are enabled whatever `end_time` says.
- event: `report.created` and `report.settled`, with `ReportData` and `ReportSettledData`, and `User.DisableReason` and `User.DisableEndTime`.

## [sdk/kotlin 0.4.0, sdk/swift 0.3.0, sdk/typescript 0.4.0] - 2027-01-01

Released as `sdk/kotlin/v0.4.0`, `sdk/swift/v0.3.0` and `sdk/typescript/v0.4.0`.

### Added

- clients: The user methods for signing in from another device, and `WardSession.signInWithDevice` in Kotlin. They need ward v0.36.0.

## [0.36.0] - 2027-01-01

Released as `v0.36.0`.

### Added

- Signing in from another device: a signed-out device shows a code or opens a page, and a user who is signed in elsewhere allows it. `SessionService` has `BeginDeviceLogin`, `GetDeviceLogin`, `SignInWithDevice` and `CancelDeviceLogin`, `AccountService` has `ClaimDeviceLogin`, `ApproveDeviceLogin` and `RefuseDeviceLogin`. The code names the sign-in and cannot collect the session. A scan is confirmed by a number shown on the waiting device, a sign-in through the browser by a value that comes back on the same computer.
- `AppService.SetDeviceLogin` (`POST /v1/apps/{app_id}:setDeviceLogin`) turns it on for an app, and `App.device_login` shows it. It is off by default.
- The errors `INVALID_DEVICE_LOGIN` and `DEVICE_LOGIN_MISMATCH`, the security events `sign_in_approved` and `sign_in_refused`, and `rate_limits.device_logins`.
- Migration `0006_device_logins` adds `apps.device_login` and the table `device_logins`. Turn it on for no app until every instance runs this version.

### Changed

- Calls of an app that an instance has in its cache no longer count against the budget for looking apps up.

### Dependencies

- Requires `ward/api v0.14.0`.

## [api 0.14.0] - 2027-01-01

Released as `api/v0.14.0`.

### Added

- [`api`](https://github.com/luminyra/ward/compare/api/v0.13.0...api/v0.14.0): the calls for signing in from another device, `AppService.SetDeviceLogin` and `App.device_login`. Servers before `v0.36.0` do not know them.

## [sdk/kotlin 0.3.0, sdk/swift 0.2.0, sdk/typescript 0.3.0] - 2027-01-01

Released as `sdk/kotlin/v0.3.0`, `sdk/swift/v0.2.0` and `sdk/typescript/v0.3.0`.

### Added

- clients: `User` has `nextUsernameChangeTime`, which ward v0.35.0 sends.
- clients: In Kotlin and Swift, `verifyEmail` takes `password` or `discardCredentials`, `confirmEmailChange` takes `password`, and `confirmOwnEmailChange` moves the signed-in user to the new address. ward v0.34.0 and later need them; TypeScript has had them since 0.2.0.

## [0.35.0, api 0.13.0] - 2026-12-31

Released as `v0.35.0` and `api/v0.13.0`.

### Added

- `AppService.SetUsernamePolicy` (`POST /v1/apps/{app_id}:setUsernamePolicy`) limits how users choose usernames: `change_interval` is the least time between two changes by the user, `hold` keeps a username from others once its owner changed it or deleted their account, and `reserved` names can be chosen by nobody. It is off by default. Like the admission policy it belongs to the pool, and `App.username_policy` shows it. The operator may give a reserved username, but none that is held.
- The errors `USERNAME_CHANGED_RECENTLY`, with `nextUsernameChangeTime` in the metadata of its `ErrorInfo`, and `USERNAME_RESERVED`. A held username answers `USERNAME_TAKEN`.
- `User.next_username_change_time` tells a signed-in user, in the answers of `/v1/me`, when they may change their username again.
- Migration `0005_username_policy` adds the policy to `apps`, `username_chosen_at` to `users` and the table `username_holds`. Set no policy, and let no new app share users, until every instance runs this version: an older one neither applies the policy nor gives it to an app that joins the pool.

### Dependencies

- Requires `ward/api v0.13.0`.

## [sdk/typescript 0.2.0] - 2026-12-31

Released as `sdk/typescript/v0.2.0`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/ward`.

## [0.34.0, api 0.12.0] - 2026-12-31

Released as `v0.34.0` and `api/v0.12.0`.

### Added

- clients: `verifyEmail` takes `password` or `discardCredentials`, `confirmEmailChange` takes `password`, and `confirmOwnEmailChange` moves the signed-in user to the new address.

### Changed

- **Breaking:** `POST /v1/users:verifyEmail` and ward's own page ask for the account's password as well as the token of the link, when the account has one. The link alone kept the password of whoever signed up with the address, who then shared the account with its owner. Pages of your own send `password`; without it the call fails with a violation of `password` and the link stays usable, also on another device. An owner of the address who did not set the password sends `discardCredentials`, which removes it with the account's sessions, as the first sign-in by code does. ward's page takes a browser that is signed in to the account instead of the password.
- **Breaking:** Moving to another address takes the user who asked for it. `POST /v1/users:confirmEmailChange` needs the account's `password` beside the token, and the new `POST /v1/me:confirmEmailChange` takes the token from a signed-in user, which is what an account without a password uses. ward's own page takes the password, or a browser that is signed in to the account. Whoever has the new address could finish the move alone, and then sign in to an account that someone else can use. A refused link stays usable.

### Dependencies

- Requires `ward/api v0.12.0` and `tick v0.4.2`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS. `KeychainSessionStore` keeps a session on iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), `KeystoreSessionStore` exists on Android only, and Android needs API 26.

### Fixed

- clients: In Kotlin, cancelling a caller of `accessToken`, `refresh` or `restore` no longer cancels a refresh that `WardSession` has sent. The rotated refresh token was lost, which ended the session.

## [0.33.0] - 2026-12-31

Released as `v0.33.0`.

### Dependencies

- Require `dove v0.7.0`, `ward/api v0.11.1`, `ward/sdk v0.15.0`.

### Added

- clients: Swift and Kotlin sessions can survive a restart: pass `KeychainSessionStore` or `KeystoreSessionStore`, or a `WardSessionStore` of your own, and call `restore`. The default stays in memory.
- clients: `finishLogout` in Swift and Kotlin completes sign-outs that did not reach ward.

### Changed

- The admission policy belongs to the pool: setting it on one app sets it for every app that shares its users, and an app that joins a pool takes the pool's policy. An account made in an open app could sign in to an invite-only one beside it.
  Migration `0004_pool_admission` gives a pool with several policies the strictest of them, which closes sign-up in an app that was open beside a restricted one. Existing accounts go on signing in. Change no sign-up policy, and let no new app share users, until every instance runs this version.
- Setting `invite_only` fails with `NO_INVITATION_KEY` while an app of the pool that takes sign-ups has no key in `beacon_tokens`. An app that is `invite_only` without a key already starts with a warning.
- ward does not start with `beacon_tokens` that are not a JSON object of strings. It ignored them before.
- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.
- clients: Swift returns the refresh token that ward sets as a cookie in `Tokens.refreshToken`.

### Fixed

- Redeeming an invitation no longer waits for Beacon inside the database transaction. The account commits with a record of the use, in `invitation_outbox` of migration `0003_invitation_outbox`, which is confirmed after, until Beacon answers. A lost reply or a crash no longer spends a code on an account that does not exist, and a slow Beacon holds no database connection.
- Signing up again after Beacon's reply was lost no longer fails with `INVITE_INVALID` for ten minutes. This needs the Beacon after v0.4.0: upgrade Beacon first. Either works with the previous version of the other.
- clients: A sign-out in the browser that did not reach ward is completed before `restore()` resumes anything, also after a reload. The cookie signed the user in again. `logoutStorage` replaces localStorage, which holds no token.
- clients: Tabs take turns refreshing where the browser has Web Locks. A tab whose request with a replaced token came late ended the session for all.
- clients: Kotlin keeps the session when a refresh fails with 403, which is a wrong setup and not a refusal, as TypeScript and Swift do.
- clients: Swift can refresh and sign out at a ward on `http://localhost`, where Foundation drops its cookie.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.15.0, api 0.11.1] - 2026-12-31

Released as `sdk/v0.15.0`, `api/v0.11.1`.

### Added

- sdk: `apps.Sweep` has a service remove what it keeps of an app whose `app.deleted` it never heard, once ward left the app out of its answers for a day, and stops when most apps seem gone. `apps.SealWardKey`, `OpenWardKey` and `WardKeyBinding`, `IsWardKey`, `KeyDigest`, `IsKeyName` and `Webhook`, whose secrets change while it serves, are what services had copies of. `ward/sdk/apps` needs conf v0.7.0.

### Changed

- api: The comments of the admission policy say that the apps of a pool share one policy.

## [sdk 0.14.0] - 2026-12-30

Released as `sdk/v0.14.0`.

### Added

- sdk: operator RPCs and invitation management in `sdk/admin`.

### Fixed

- sdk: `MachineTokens` signs its assertions for `<Issuer>/oauth2/token`, whatever `TokenURL` says, so a machine can reach ward at another address, such as inside the cluster. ward answered `invalid_client` before. No change to ward is needed.
  A wrong `Issuer` with the right `TokenURL` used to work, as `Issuer` was then not used, and now fails with `invalid_client`: set `Issuer` to ward's public URL, its `issuer` setting, before upgrading.

## [0.32.0, api 0.11.0] - 2026-12-30

Released as `v0.32.0`, `api/v0.11.0`.

### Added

- Support per-application registration policies and invite code redemption through Beacon.

## [0.31.2, sdk 0.13.0] - 2026-12-30

Released as `v0.31.2`, `sdk/v0.13.0`.

### Added

- Use `UserFromContext` and `Identity.DisplayName` for verified user access and display names.
- Resolve ownership and read-only status together with `Directory.KeyAccess` and `ConfirmAccess`.

### Changed

- Share Consul environment resolution and retain validation of removed settings.

## [0.31.1, api 0.10.1, authz 0.3.1, sdk 0.12.1] - 2026-12-29

Released as `v0.31.1`, `api/v0.10.1`, `authz/v0.3.1`, `sdk/v0.12.1`.

### Dependencies

- [`ward`](https://github.com/luminyra/ward/compare/v0.31.0...v0.31.1) updates its Go module dependencies, including `dove/smtp v0.5.0`, `memo v0.9.4`, `obs/otelcask v0.1.6`, `obs/oteldove v0.4.0`.
- [`api`](https://github.com/luminyra/ward/compare/api/v0.10.0...api/v0.10.1) updates its Go module dependencies, including `trans/rest v0.7.1`.
- [`authz`](https://github.com/luminyra/ward/compare/authz/v0.3.0...authz/v0.3.1) updates its Go module dependencies, including `seal v0.11.0`.
- [`sdk`](https://github.com/luminyra/ward/compare/sdk/v0.12.0...sdk/v0.12.1) updates its Go module dependencies, including `resil v0.8.1`, `seal v0.11.0`, `ward/api v0.10.0`.

## [0.31.0] - 2026-12-28

Released as `v0.31.0` and `api/v0.10.0`.

### Added

- Send `"closeSignUp": true` to `POST /v1/apps` to close sign-up before the app becomes visible. The creation response includes `"signUp": []`. Omitting the field keeps email sign-up open. The setting applies only to the new app, even when it shares users with another app.
- Deploy this version of Ward before relying on closed sign-up at creation in Deck. Older servers may ignore the field.

## [0.30.0] - 2026-12-28

Released as `v0.30.0`.

### Before you deploy

- Replace Luminyra's other services first, and ward last. An older bell, till, coffer, murmur, mast or atoll reads `app.deleted` and passes over it, and does not hear of that app again.

### Added

- **Event `app.deleted`.** Deleting an app tells the services that hear ward over NATS, and the webhooks of the configuration that take the type or every type, so that they delete what they keep of the app. Before, they were told nothing. The app's own webhooks go with the app and hear nothing. No configuration or database change is needed; an app deleted before this version is not told of.
- event: `AppDeleted` and `AppData`. sdk: `Events.App`; `apps.Directory.WhenDeleted`, which has a service delete an app only once ward itself says that it is gone; and `Ended` refuses the tokens of a deleted app.

### Changed

- The standalone `web/` directory has been removed. Use the [ward management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/ward).

## [sdk 0.12.0] - 2026-12-28

Released as `sdk/v0.12.0`.

### Added

- `Events.App` and `apps.Directory.WhenDeleted` let services confirm a deletion before cleaning up. `Ended` also rejects tokens for deleted apps.

## [event 0.6.0] - 2026-12-28

Released as `event/v0.6.0`.

### Added

- `AppDeleted` identifies a deleted app. `AppData` carries its ID to consumers.

## [0.29.0] - 2026-12-27

Released as `v0.29.0`.

### Changed

- Web console: a user, an organization and a machine open in a dialog over the list, each with an address of its own. The list keeps its filters and its place.

## [0.28.0] - 2026-12-27

Released as `v0.28.0`.

### Before you deploy

- **Breaking:** the NATS subjects of events have the app's ID: `ward.events.<app ID>.<type>`, before `ward.events.<type>`. The stream takes both, as it is over `ward.events.>`, and no database change is needed. A consumer with a filter such as `ward.events.user.>` no longer hears of anything: let it finish what waits, then replace it with one whose filter is `ward.events.*.user.>`. One with the filter `ward.events.>` goes on. What waits in `event_outbox` goes out on the subject it was staged with, also from the new ward. So replace ward first; wait until `SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` has been 0 once since the new one started; let the old consumer finish; and replace it then, within the time that the stream keeps events. NATS permissions that name types after `ward.events.` need the app's token too.
- **Breaking:** `coffer_origin` (`WARD_COFFER_ORIGIN`) is gone, and `authz.enabled` (`WARD_AUTHZ_ENABLED`), off by default, takes its place: it serves `/v1/authz/` to Coffer and Atoll, whichever you deploy. Remove `coffer_origin` even where it is empty, as it was in `deploy/ward.toml`: ward refuses to start with it, and says so. Where it had a value, add `enabled = true` under `[authz]`. `ward check` of the new version finds it, also in the Consul key and in the environment, before you replace ward.
- **Breaking:** Coffer up to v0.11.3 and Atoll up to v0.9.0 do not work with this ward, whether `authz.enabled` is on or off. They ask `/v1/authz/check` and `/v1/authz/identity`, which are gone, take the 404 for a refusal, and answer every use of a credential and every new sandbox with a 403. Upgrade them together with ward, to versions that ask `POST /v1/authz/principals`.
- **Breaking:** `0001_init` changes in place: `ward_delegations` is gone, and apps have icons and a record of who changed them. A database made by v0.27.0 fails cask's checksum check: recreate it, or stop ward, back the database up and run this before the new version starts. It deletes the delegations that ward kept, which only those versions of Coffer and Atoll read; the newer Coffer keeps grants of its own, and they are made anew there:

  ```sql
  BEGIN;
  DROP TABLE ward_delegations;
  ALTER TABLE apps ADD COLUMN icon text NOT NULL DEFAULT '';
  ALTER TABLE secret_keys ADD COLUMN read_only boolean NOT NULL DEFAULT false;
  CREATE TABLE app_icons (
      app_id uuid    NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
      size   integer NOT NULL,
      digest text    NOT NULL,
      image  bytea   NOT NULL,
      PRIMARY KEY (app_id, size)
  );
  CREATE TABLE app_events (
      id         uuid        PRIMARY KEY,
      app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
      kind       text        NOT NULL,
      user_id    uuid        REFERENCES users (id) ON DELETE SET NULL,
      at         timestamptz NOT NULL,
      ip         text        NOT NULL,
      user_agent text        NOT NULL,
      key_hint   text        NOT NULL DEFAULT ''
  );
  CREATE INDEX app_events_app ON app_events (app_id, id);
  CREATE INDEX app_events_age ON app_events (at);
  CREATE INDEX app_events_user ON app_events (user_id);
  UPDATE cask_migrations SET checksum = 'e279521e4a95916e684c9178220019f4588ca76398458a0bbc35b35fd7d56411' WHERE version = 1;
  COMMIT;
  ```

  A database of a ward built from main before keys that only read, whose checksum is `8733109b…`, takes this instead:

  ```sql
  BEGIN;
  ALTER TABLE secret_keys ADD COLUMN read_only boolean NOT NULL DEFAULT false;
  ALTER TABLE app_events ADD COLUMN key_hint text NOT NULL DEFAULT '';
  UPDATE cask_migrations SET checksum = 'e279521e4a95916e684c9178220019f4588ca76398458a0bbc35b35fd7d56411' WHERE version = 1;
  COMMIT;
  ```

  That ward runs on the new columns too. To go back to it and keep what was written since, stop ward and set the checksum back to `8733109bd681bd62b0049d18ba5d98b498b9a91d139849f8ad821db0bdd15185`; it refuses keys that only read, and so do the services that were given one. Leave the columns, and when you upgrade again run the last statement alone.

  A database of a ward built from main in between, whose checksum is `73c4f61d…`, has no `ward_delegations` anymore: leave out the line that drops it.

- Going back to v0.27.0 takes the database back too, or it refuses to start with `migration checksum mismatch`. Remove `[authz]` from the configuration, and `WARD_AUTHZ_ENABLED` from the environment. Then restore the backup you made before the upgrade, which loses what ward wrote since; or stop ward and run this, which keeps that, brings the table back empty and deletes the icons of apps:

  ```sql
  BEGIN;
  DROP TABLE app_events;
  DROP TABLE app_icons;
  ALTER TABLE apps DROP COLUMN icon;
  DELETE FROM secret_keys WHERE read_only;
  ALTER TABLE secret_keys DROP COLUMN read_only;
  CREATE TABLE ward_delegations (
      id uuid PRIMARY KEY,
      app_id uuid NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
      organization_id uuid REFERENCES organizations(id) ON DELETE CASCADE,
      grantor uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      subject uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      target text NOT NULL,
      resource text NOT NULL,
      action text NOT NULL,
      repository_id text NOT NULL,
      approval_required boolean NOT NULL,
      expires_at timestamptz NOT NULL,
      version bigint NOT NULL DEFAULT 1,
      revoked_at timestamptz
  );
  CREATE INDEX ward_delegations_subject ON ward_delegations(app_id, subject);
  CREATE INDEX ward_delegations_org ON ward_delegations(organization_id);
  CREATE INDEX ward_delegations_grantor ON ward_delegations(grantor);
  UPDATE cask_migrations SET checksum = 'b3fb2f25177aba79db56d3081b85bfc56411e1bfa2002a8334b3e80216a48221' WHERE version = 1;
  COMMIT;
  ```

- The web console needs ward's origin in `img-src` of its `Content-Security-Policy`, beside `connect-src`, or it shows letters in place of icons. The nginx image does it by itself. Replace ward before the consoles: an older ward knows nothing of icons, and a new console shows letters with it.

### Added

- **Secret keys that only read.** `CreateSecretKey` with `readOnly`, and the console, make a key, beginning with `rk_`, that looks up an app's users, roles, organizations, push targets and single machines, and can do nothing else: not sign in, trade a token, or change anything. ward holds it to a list of methods, which a new method is not on. What a key may do is fixed when it is made, and existing keys keep doing everything. `GET /v1/access/key` tells a service which kind it was given. The sdk and `leavers` take both.
- Making and revoking a secret key is recorded: `GET /v1/apps/{app_id}/events` has `secret_key_created`, `read_only_key_created` and `secret_key_revoked`, with `keyHint`, and the console shows them.
- `AccessService.ListUsersWithRoles`, `GET /v1/access/users?roles=…`, lists for an app's backend the users who hold any of some roles in the app and may sign in, such as those to tell of something that waits for an administrator. No database change is needed.
- **Icons of apps.** `POST /v1/apps/{app_id}:setIcon` takes a PNG, JPEG or WebP image, from which ward makes square PNG images of 64, 128 and 256 pixels, without the metadata, and keeps them in its database; `:removeIcon` takes the icon away. The console has both in an app's settings. The login pages show the icon, or the letters of the app's name, and `App` has `icon_url`. See [Names and icons of apps](README.md#names-and-icons-of-apps).
- `GET /oauth2/apps?app_id=…` tells anyone the names and icons of up to 50 apps whose IDs they have, and `ward.AppProfiles` of the sdk reads it. Set a name or an icon at ward, and Luminyra's consoles show it.
- `GET /v1/apps/{app_id}/events` lists who set and removed an app's icon, for `events.retention`.

- sdk: `apps`, for a service whose operators choose at run time which apps it serves: `Directory` asks ward for the names and icons of apps, whether it has one, and whether a secret key is one of an app's, with `CheckReader` one that only reads, and `Verifier` checks the tokens of apps that come and go, in gRPC calls and HTTP requests, with one cache of ward's keys for all of them, and refuses those of an app that is not served with `ErrNotServed`, which trans answers with 403, and a line in its `Logger` that names the app.
- sdk: `Verifier.ForApps` returns a verifier for other apps that shares ward's keys.
- sdk: `leavers`, with which a service finds whom ward deleted without its hearing of it, and deletes what it keeps of them, by a command of its own. It asks ward about everyone the service has, and is careful about what counts as deleted. It stops when the newest of them are missing at ward, as after a restore from a backup.
- `ward check -config ward.toml` validates the configuration and exits, as `quay check`, `mast check`, `bell check` and `till check` do. Besides what loading reports, a leftover `coffer_origin` included, it finds what only a start did: signing keys that cannot be read, missing or foreign certificates under `[identity]`, a malformed database URL or listen address, two listeners on one port, a NATS credentials file that cannot be used. It contacts no server but Consul, when the configuration comes from there, and changes nothing.
- Every event has `data.userId`, whom it is about: the user of the user events, and the machine of the machine events, too. Webhooks have it as well, and are otherwise as they were.
- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- `event.Subjects(prefix, app)` and `event.Filter(prefix, app, types)`.
- Events on NATS say their `content-type`.
- `authz.enabled`. While it is off, `/v1/authz/` answers whoever asks with a 404 whose reason is `AUTHZ_DISABLED`, and the authz client returns `authz.ErrDisabled`, which matches `authz.ErrUnavailable`. It returned `authz.ErrDenied`, so that Coffer and Atoll refused everyone with a 403.
- The web console can be embedded in [deck](https://github.com/luminyra/deck), one console for all services: `web/` is a package that exports its pages, a card for deck's first page, and what ward knows of one user. By itself it works as before.
- sdk: `Ended` remembers the sessions that ward ended and the users and machines that it disabled or deleted, as its events tell, for as long as an access token from before may last. With `apps.Verifier.Ended`, or `Ended.Check`, a service refuses such a token at once instead of up to 15 minutes later.
- `mail.transport` (`WARD_MAIL_TRANSPORT`), `smtp` by default. With `bell`, ward hands its mail to bell at `mail.bell.url`, signed with `mail.bell.secret`, in place of sending it itself. ward still words the mail and keeps it in its outbox until bell has it. It needs a bell with `ward.mail`. Before you go back to an older ward, remove the `mail` section from its configuration file: it refuses to start with a key that it does not know.

### Changed

- **Breaking:** ward refuses to start with a `telemetry.otlp_endpoint` that is not `host:port` or a gRPC target. With `http://collector:4317` it started and never exported anything: write `collector:4317`, and `otlp_insecure = true` when the collector has no TLS.
- Errors about the URLs of the database and NATS and about `telemetry.otlp_endpoint` say what the setting must look like, at startup too, and no longer quote it, as it may hold a password. The log of the configuration at startup hides `nats.url`, which it showed with its password, and `services.accounts.secret_hash`.
- **Breaking:** each server in `nats.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it. The log of the configuration hides the query of an address too, such as a token in the URL of a webhook.
- An error about a value in the configuration file that is not TOML or has the wrong type, such as a string or a number without its quotation marks, names the line and no longer quotes the value, which may be a secret. An error about `tokens.signing_keys` names the setting.
- `event.Subject` takes the app, `event.Subject(prefix, app, type)`, and so does the SDK's `Subjects(prefix, app)`, as those of the other services do. An empty app takes every app's.
- The SDK drops an event without a type as malformed, and logs it, rather than in silence. A `Webhook` with `AppSecrets` alone answers 401 to a body that it cannot tell the app of, one without a type included.
- **Breaking:** the user in the user events has no `phone` and no `phoneVerified`: ask ward for the number, with `Users.Get`. `user.deleted` has the user's ID and nothing else, before also the email address, the names, the phone number and the picture they had. A field that is empty or false is left out of the body. Events that ward staged before the upgrade go out as they are.
- authz: a 404 without that reason, as of a server that is no ward, is `authz.ErrUnavailable`, no longer `authz.ErrDenied`.
- authz: `NewHandler(db, authenticate, logger, callers...)` takes no client of Coffer. `Actor` has `Kind`, `App`, `Org`, `User` and `Key` alone.
- The web console is blue until another color is picked, so that one sees which console it is. The crumbs stand in the top bar.
- In the web console users, machines and organizations are disabled, deleted or renamed from their row.
- A mail whose link or code expired while it waited to be sent, as during a long outage of the mail server, is logged and dropped rather than sent.

### Removed

- The delegations that ward kept, which Coffer and Atoll no longer ask for since Coffer decides itself: `GET /v1/authz/identity`, `/v1/authz/grants` and `POST /v1/authz/check`, their table, and in authz `Handler`, `Current`, `Create`, `Get`, `Revoke`, `Check`, `Decision`, `Grant`, `Request`, `Scope`, `MaxLifetime` and the effects and actions. `POST /v1/authz/principals` stays, and tells the caller what `identity` did. Ward calls Coffer no more.

### Fixed

- `ward check` takes a `database.password` set apart from the URL. It refused every configuration that had one, with `password needs url to be a URL with a user`, though ward started with it. With a URL that a password cannot be added to, which ward does not start with, the error now names `database.password`.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: ward does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

## [sdk 0.11.0] - 2026-12-27

Released as `sdk/v0.11.0`.

### Added

- sdk: the packages `apps`, for a service whose operators choose its apps while it runs, and `leavers`, with which a service finds whom ward deleted without its hearing of it.
- sdk: `Ended`, which refuses the tokens of sessions, users and machines that ward ended, and `Verifier.ForApps`.
- sdk: `Events.AppID`: a receiver that serves one app names it, and events of any other are logged and dropped.

### Changed

- **Breaking:** sdk: `Subjects` takes the app, `Subjects(prefix, app)`. An empty app is every app.
- sdk: requires api v0.9.0, event v0.5.0 and dove/envelope v0.2.0.

## [event 0.5.0, api 0.9.0, authz 0.3.0] - 2026-12-27

Released as `event/v0.5.0`, `api/v0.9.0`, `authz/v0.3.0`.

### Added

- event: `Subjects` and `Filter`, and `userId` in the data of every event about a user or a machine.
- api: `ListUsersWithRoles` and `GetCallingKey` of the access API; `SetAppIcon`, `RemoveAppIcon`, `ListAppEvents` and `App.icon_url`.
- authz: `ErrDisabled`, for a ward whose `authz.enabled` is off. It matches `ErrUnavailable`.

### Changed

- **Breaking:** event: `Subject` takes the app, `Subject(prefix, app, type)`, which is part of the subject.
- **Breaking:** authz: `NewHandler` takes no client of Coffer, and `Actor` has `Kind`, `App`, `Org`, `User` and `Key` alone.
- event: a field of `User` that is empty or false is not in the body, and a deleted user has the ID alone.
- event: requires dove/envelope v0.2.0.

### Removed

- **Breaking:** event: `User.Phone` and `User.PhoneVerified`. Ask ward for the number.
- **Breaking:** authz: delegations: `Scope`, `Request`, `Grant`, `Check` and `Decision`, with the methods `Current`, `Create`, `Get`, `Revoke` and `Check` of `Client`, and `Handler`.

## [0.27.0] - 2026-12-24

Released as `v0.27.0`.

### Before you deploy

- **Breaking:** `0001_init` changes in place: `users` gains `picture` and `apps` gains `picture_url`. A database made by an earlier version fails cask's checksum check: recreate it, or stop ward, back the database up and run this on the database of v0.26.0, before the new version starts:

  ```sql
  BEGIN;
  ALTER TABLE apps ADD COLUMN picture_url text NOT NULL DEFAULT '';
  ALTER TABLE users ADD COLUMN picture text NOT NULL DEFAULT '';
  UPDATE cask_migrations SET checksum = 'b3fb2f25177aba79db56d3081b85bfc56411e1bfa2002a8334b3e80216a48221' WHERE version = 1;
  COMMIT;
  ```

- Before you go back to an older ward, remove `look_domain` from its configuration: it refuses to start with a key that it does not know. The consoles' `config.json` may keep theirs, which an older console ignores.

### Added

- Users have a `picture`: an `https` URL, or a key that the app understands, such as of an object in its storage, since ward stores no files. It is in `User` wherever the API returns one, and in the `user.*` events of a user who has one. Users set it with `UpdateProfile`, where a request for a picture alone keeps the name, and the operator with `CreateUser`. Apps that share users share it, and deleting a user removes it.
- `POST /v1/users/{user_id}:update` for an app's backend and `POST /v1/apps/{app_id}/users/{user_id}:update` for the operator change a user's display name and picture, whichever is given.
- The `picture` claim in ID tokens, under the `profile` scope, and at `/oauth2/userinfo`, always a URL. `POST /v1/apps/{app_id}:setPictureURL` says where the pictures are that users have by key, such as `https://cdn.example.com/{key}`; until it is set, a key gives no claim. Access tokens do not carry it.
- `take_picture` of an identity provider, off by default: an account made at the first sign-in with it takes the picture the provider tells, WeChat's `headimgurl` included, as it takes the name.
- The web console draws how users sign in: from each app, through the ways it has on, to the users it lets in, so that apps that share their users end in one place. Pressing an app turns its password or its one-time code on or off there. On a phone, and for who prefers it, the same is a table.
- The webhooks page draws which events go to which address, and marks the events that go nowhere.
- The machines page counts the machines that work, whose key ends soon or has ended, that have no key or are disabled, and shows those of one state. The record of a user sums up their sign-ins, with the address behind most of the refused ones.
- A webhook's form suggests the `machine.*` events.
- `look_domain` (`WARD_LOOK_DOMAIN`), empty by default: ward's login page and the web consoles below that domain share the language and the scheme a user picks, and the consoles the theme color. Each console names the same domain in its `config.json`.

### Changed

- When ward cannot be reached, or a proxy answers for it, the console says so in its own language, with the original message under it.
- The edges of fields and buttons in the web console are lighter and alike, and darken when pointed at or when the system asks for more contrast; a field, its label and the button beside it line up, and the login pages match. The last day of a machine's key is picked from a calendar in the console's language, not the browser's own date field.
- The language, the theme color and the scheme are three buttons in the console's top bar. The user menu no longer has them, and on a phone it shows the picture alone.
- On ward's login page the language is an icon, as the scheme beside it.
- The lock and key on the login pages and console load from the Luminyra image CDN. The earlier login image URL redirects to the same picture.

### Fixed

- The console takes over a language and a scheme from its address only when they come with the answer to its own sign-in.
- What the console says about a sign-in that failed is in the language of the page.
- The login pages show a new picture as soon as ward has one. Its address now ends in a digest of it, `/oauth2/picture.webp?v=<digest>`, and may be cached for a year; caches kept the picture of `/oauth2/picture.webp` for a day. That address still works, and is cached for 5 minutes.

## [sdk 0.10.0] - 2026-12-24

Released as `sdk/v0.10.0`.

### Changed

- sdk: requires api v0.8.0, event v0.4.0 and trans/rpc v0.8.1.

## [event 0.4.0, api 0.8.0] - 2026-12-24

Released as `event/v0.4.0`, `api/v0.8.0`.

### Added

- api: `User.picture`, `CreateUserRequest.picture`, `UpdateProfileRequest.picture`, `UserService.UpdateUser`, `UserAdminService.UpdateAppUser`, `AppService.SetPictureURL`, `App.picture_url` and `IdentityProvider.take_picture`.
- event: `User.Picture`, left out of the body when empty.

## [0.26.0] - 2026-12-23

Released as `v0.26.0`.

The schema is unchanged.

### Before you deploy

- atoll lets whoever ward allows create sandboxes: once ward is upgraded, a machine with the `sandbox_builder` role, in its app and for a machine of an organization also there, can create sandboxes, without any change to atoll. Look at which machines have the role first, and take it from those that should not.
- The picture of the login pages is at `/oauth2/picture.webp`, no longer at `/oauth2/pass.webp`. A proxy that passes only some paths must pass the new one.
- Before you go back to an older ward, remove `service_lookups` under `[rate_limits]` from its configuration file: it refuses to start with a key that it does not know.

### Added

- `/v1/authz/` takes the access tokens of machines. A machine is always an agent and never a manager, whatever its roles, and is refused as soon as it is disabled, moves to another organization, loses the key its token was issued for or its owner may no longer sign in.
- `POST /v1/authz/principals`, and `Principals` in the authz client: the caller and up to 16 principals it may know of, with their state and roles as they are now. `Actor` gains `Kind` and `Owner`.
- ward's login pages have a menu for the language and one for light, dark or the system's scheme. A pick is kept in a cookie and loses neither the request nor what was typed; the menus work without JavaScript.
- `/oauth2/authorize` and `/oauth2/logout` take `ui_locales`, and `ui_theme`, ward's own. An app that sends `ui_theme` gets what was picked back with the `code`. The console does.
- `rate_limits.service_lookups` (`WARD_RATE_LIMITS_SERVICE_LOOKUPS`), `1200/1m burst=200` by default: the lookups of one caller by one platform service at `/v1/authz/`. They no longer count against `rate_limits.client_ip`, which still bounds calls without a service identity.

### Changed

- The console and the login pages have a new look: white cards on a cool page, in place of tickets on paper. The overview shows, in place of a large drawing, ward's figures, what needs doing, such as keys about to expire, and the apps.
- The console's shell, tables, forms and dialogs come from `@luminyra/console`, the package Luminyra's consoles share, in place of its own copies. Pages, fields and permissions are the same.

### Fixed

- A list that could not be read says why in place of its rows, and no longer also says that it is empty.
- In the user menu, the arrow keys reach the theme colors.
- The page shown while the session is read has the sidebar as wide as the console's, so the page no longer shifts when it opens, and the console has one main landmark.
- A detail page has its heading while it loads.
- A quick second click on the button of a dialog or a form no longer sends it twice.

## [authz 0.2.0] - 2026-12-23

Released as `authz/v0.2.0`.

### Added

- authz: `Client.Principals`, for `POST /v1/authz/principals`: the caller and up to `MaxPrincipals`, 16, principals it may know of, with their state and roles as they are now.
- authz: `Actor` gains `Kind`, a user or a machine, and `Owner`, a machine's. `Handler` takes the machines whose tokens `Authenticate` verified, and checks the machine, its key and its owner on every call.

## [0.25.0] - 2026-12-23

Released as `v0.25.0`. The schema is unchanged. Only the login page and the console change.

### Changed

- ward's login page is a ticket that fills the window: the form on its blue body, and the whole drawing on the stub, which is at the top on a phone. Its paths, fields and texts are the same.
- The console is that ticket unfolded. The way around it is on a calm blue field, the page is on a white sheet torn along the same perforation, which shows in the dark too, and apps, people, organizations, machines and your own account each have a ticket. The first eight apps never share a color.
- The console's tables fit windows from 1024 to 1920 pixels wide, and long addresses no longer push a user's state off the screen.
- The console takes its ticket look from `ticket.css` of `@luminyra/theme`.

### Fixed

- The console shows its loading placeholders, which were invisible, and no empty table frame above an error.
- The console's text is no longer blurred in Safari after a page opens.
- On the login page, the passkey button no longer touches the buttons of the sign-in providers.

## [0.24.0] - 2026-12-23

Released as `v0.24.0`. The schema is unchanged.

### Changed

- Authenticator passwords are checked by `github.com/luminyra/seal/otp`, with the same parameters: every enrolled authenticator keeps working, and the enrolment URIs are the same. For a user without an address, number or username, as one who signs in at an identity provider alone, the URI names the user's ID as the account, which was empty, and control characters in the app's name are left out of it.

### Fixed

- ward creates its NATS stream again when the stream is deleted while ward runs. Events stayed in the outbox until a restart.
- The console writes dates and times in its own language. They followed the browser's, so a Chinese console in an English browser said "2 minutes ago".
- The rail that collapses the console's sidebar stays inside the sidebar's edge. It reached 8px past it, which could show as a step in the edge.

## [sdk 0.9.0] - 2026-12-23

Released as `sdk/v0.9.0`.

### Changed

- sdk: `Events.Dove` and `NewConsumer` drop an event whose type or data does not decode as permanent, as they did a body that is not JSON. It was delivered again up to `MaxAttempts`, which for some consumers is without end. A function's own error is still delivered again, unless it matches `event.ErrMalformed`. `Events.Handle` fails with an error matching `event.ErrMalformed`.
- sdk: `Webhook.Handler` answers 204 to a signed event that does not decode, after logging it, instead of 500, for which ward sent it again for three days and held back the user's later events. The handler is now a `hail.Receiver`: its log messages are `webhook failed` and `webhook dropped` with `source=ward`, in place of `ward webhook failed`, and it logs refused signatures at the debug level.
- sdk: requires api v0.7.0, event v0.3.0, dove v0.6.0, hail v0.10.0 and trans/rpc v0.8.0.

### Fixed

- sdk: a second `ForEndUser` on a context replaces the address and User-Agent of the first. It sent both, and ward then ignored the address and kept the first User-Agent.

## [event 0.3.0, authz 0.1.0, api 0.7.0] - 2026-12-23

Released as `event/v0.3.0`, `authz/v0.1.0`, `api/v0.7.0`.

### Added

- event: `ErrMalformed`, and `TypeOf` and `Decode`, which decode a body and fail with an error matching it.

### Removed

- **Breaking:** api: the package `github.com/luminyra/ward/api/event`, deprecated aliases of `github.com/luminyra/ward/event`. Import that module instead; the names are the same. The api module no longer depends on it.

### Changed

- **`github.com/luminyra/ward/authz` is a module of its own**, which depends on seal alone. Its import path and API are the same; add the module to `go.mod`. It cannot be used together with ward v0.23.1 or earlier, whose module holds a package of the same path: drop the requirement of `github.com/luminyra/ward`.
- event: `Type`, `Message` and `ErrMalformed` are those of `github.com/luminyra/dove/envelope`, a new dependency that itself has none; the bodies on the wire are the same. The text of `ErrMalformed` is `malformed event body`. In the sdk, the error of a body that does not decode no longer starts with `ward: `.

## [0.23.1] - 2026-12-23

Released as `v0.23.1`. Only the console changes.

### Fixed

- On a phone, the console's page after a failed sign-in no longer has two stray notches.

## [0.23.0] - 2026-12-23

Released as `v0.23.0`. The schema is unchanged.

### Added

- An app can close sign-up: `POST /v1/apps/{app_id}:setSignUp` takes no identifiers, and ward's login page then says to ask an administrator for an account.
- The login page names the host the user goes back to.

### Changed

- ward's login page has a new look: a pass on a blue field, with a picture on its stub that ward serves at `/oauth2/pass.webp`. A proxy that passes only some paths must pass that one too.
- The console has the login page's look, shows its apps as passes, and lays settings out in rows that offer to save once something changed.
- The console goes straight to ward's login page instead of showing a page with a button first, and creates apps closed to sign-ups unless told otherwise.

### Fixed

- Switching the console between light and dark no longer inserts a `<style>` that its Content-Security-Policy blocks.

## [0.22.0] - 2026-12-23

Released as `v0.22.0`.

### Added

- `ward bootstrap -console URL -admin NAME` gives ward its first administrator: it creates the web console's app, under the same ID in every ward, and a user with the role `ward.admin` and a temporary password, which the first sign-in replaces. `-recover` lets an administrator who is locked out back in.
- Temporary passwords: a sign-in with one on ward's login page asks for a password of the user's own, and over the API fails with `PASSWORD_CHANGE_REQUIRED`.

### Changed

- An empty `console.app` is the app that `ward bootstrap` creates, instead of none.
- The console's app cannot be deleted (`CONSOLE_APP`), and ward's last administrator cannot be disabled, deleted or lose the role (`LAST_ADMINISTRATOR`).
- **Breaking:** `0001_init` changes in place: `users` gains `password_temporary`. A database made by an earlier version fails cask's checksum check. Drop and recreate it, or keep its data: stop ward, dump it with `pg_dump --data-only --exclude-table=cask_migrations`, start this version once on a fresh database so that it creates the schema, stop it, and restore the dump with `psql --single-transaction`.

## [0.21.0] - 2026-12-23

Released as `v0.21.0`, with `api/v0.6.0`. The schema is unchanged.

### Added

- A web console in `web/`, a static site deployed apart from ward, that manages every app: its users, organizations, machines, sign-in, providers, emails, webhooks, secret keys and settings, and the operator's own account. English and Chinese, light and dark.
- `[console]` names the app (`console.app`) whose signed-in users administer ward when they hold one of `console.roles`, `ward.admin` by default. The admin token works as before, and without `console.app` it stays the only way in.
- An operator acts for an app, on its users' roles, organizations and machines, by naming it in the `X-Ward-For-App` header.
- `POST /v1/apps/{app_id}/users/{user_id}:setPassword` gives a user a new password, ending their sessions, and creating a user takes a `password` in place of a `passwordHash`.

### Changed

- Allowed origins may send `PATCH` and `DELETE` and the `X-Ward-For-App` header.
- ward's login page is a clearer blue, with white on it easier to read in the dark.

## [api 0.6.0] - 2026-12-23

Released as `api/v0.6.0`.

### Added

- `UserAdminService.SetPassword`, and `CreateUserRequest.password`.

## [0.20.1] - 2026-12-22

Released as `v0.20.1`.

### Security

- Requires seal v0.9.2, which keeps service tokens on the origin they were sent to when a redirect leaves it.
- Client spans record query values in `url.full` as `REDACTED`, so credentials in URLs no longer reach the trace backend (obs/telemetry v0.9.0).

### Changed

- The `http.server.*` metrics no longer carry `server.address` and `server.port`, which came from the client's `Host` header: update dashboards and alert rules that use them (obs/telemetry v0.9.0).

### Fixed

- A client's key that is not valid UTF-8 or holds a NUL no longer trips the shared rate limits' store breaker for everyone, and a call that gives up waiting no longer lets more than the burst through (resil v0.7.2).
- A NATS connection survives refused credentials, such as during a rotation, instead of closing for good. Consumers whose durable or stream was deleted stop with an error, which ends ward so that it subscribes again on restart, instead of idling unnoticed (dove/nats v0.7.3).
- A webhook failure whose text holds NUL or invalid UTF-8 is retried with backoff instead of every few seconds (hail v0.9.3).

## [sdk 0.8.3] - 2026-12-22

Released as `sdk/v0.8.3`.

### Security

- sdk: requires seal v0.9.2, which rejects a replayed HMAC-signed request whose body was held back past the skew window.

### Changed

- sdk: requires api v0.5.0 and hail v0.9.3.

## [0.20.0] - 2026-12-21

Released as `v0.20.0` and `api/v0.5.0`.

### Changed

- **Breaking:** every outbound endpoint has an explicit `enabled` switch, off by default. An endpoint that is not enabled is sent nothing, and its URL, secrets and other fields are not checked, so a half-filled or stale one never stops ward from starting; enabled, it is checked as before. Configurations must add `enabled = true` to keep sending:
  - `[[webhooks]]`: `disabled` is replaced by `enabled`. Only enabled webhooks count towards the limit of 20 and must have different names.
  - `[sms]`: new `enabled` (`WARD_SMS_ENABLED`); `sms.url` is required when it is set. An empty `sms.url` no longer turns texts off by itself.
  - An app's webhooks: the `disabled` column of `app_webhooks` becomes `enabled`, default `false`, in `0001_init.sql`. api: `Webhook.disabled` (field 6) and `UpdateWebhookRequest.disabled` (field 6) are reserved and replaced by `Webhook.enabled` (field 10) and `UpdateWebhookRequest.enabled` (field 7); `CreateWebhookRequest` takes `enabled` (field 5). A webhook created without `enabled: true` is sent nothing until `UpdateWebhook` enables it.
- Built against api v0.5.0.

## [0.19.1] - 2026-12-21

Released as `v0.19.1`, `sdk/v0.8.2` and `api/v0.4.1`.

### Changed

- The `whsec_` secrets of `webhooks` and `sms.secret` must decode to at least 16 bytes (hail v0.9.1): a shorter one stops ward at startup and on reload. Secrets that ward generates, and `whsec_$(openssl rand -base64 32)` as `deploy/ward.toml` suggests, are long enough.
- The dove metrics of `oteldove` v0.3.0 carry `messaging.destination.template` instead of `messaging.destination.name`; update dashboards and alert rules that filter on the old attribute.
- sdk: `AsUser` replaces an authorization the context already carries instead of adding a second one, which ward now refuses.
- Built against the latest Luminyra libraries (cask v0.7.0, codec v0.6.0, conc v0.5.1, conf v0.5.1, conf/consul v0.5.2, disc v0.5.2, dove v0.5.2, dove/nats v0.7.2, dove/outbox v0.5.1, dove/smtp v0.3.2, hail v0.9.2, ioc v0.4.0, memo v0.9.2, obs/oteltrans v0.5.0, obs/oteldove v0.3.0, obs/telemetry v0.8.1, resil v0.7.1, seal v0.9.1, srv v0.8.2, tick v0.3.1, trans v0.7.1, trans/rpc v0.7.1, trans/rest v0.6.1, writ v0.5.0, writ/otelwrit v0.3.0, writ/writsql v0.4.1). sdk requires hail v0.9.2, seal v0.9.1, trans/rpc v0.7.1 and api v0.4.1; api requires trans/rest v0.6.1.

### Fixed

- A gRPC call with more than one `authorization` value is refused as unauthenticated before any method runs, so a method open to anonymous calls no longer sees such a call as anonymous (trans/rpc v0.7.1).
- A webhook or SMS secret left empty, as by a missing environment variable, can no longer sign or verify a request (hail v0.9.1).
- An outbox row that a slow but working broker left no publishing time no longer uses up its attempts and becomes a dead letter (dove/outbox v0.5.1); a message with a header key NATS cannot carry is dead-lettered instead of retried for ever, and a lease renewal in flight when a source closes no longer strands its message until `AckWait` (dove/nats v0.7.2).
- Durable tick entries that no longer decode are disabled instead of failing every run, and a store call times out after 30 seconds (tick v0.3.1).
- Refused commands no longer mark their spans as errors, and a failed span's description is its `error.type` (writ/otelwrit v0.3.0).
- Consul configuration watches start their blocking queries at least a second apart, and a KV response over 1 MiB is refused (conf/consul v0.5.2).
- An API key check whose request ends while the key store is still answering fails as unavailable instead of unauthenticated (seal v0.9.1).


## [0.19.0] - 2026-12-20

Released as `v0.19.0` and `sdk/v0.8.1`.

### Changed

- The delegation API (`authz`) answers 429 for a caller over its lookup budget, in place of 503, and logs each failure it answers with 503 at error level, with the method, path and cause. `authz.NewHandler` takes a `*slog.Logger` (nil for `slog.Default`) before the callers; `authz.Handler` logs to `slog.Default`. The client returns the new `authz.ErrRateLimited` for 429, which matches `authz.ErrUnavailable` too, so consumers that stop on `ErrUnavailable` behave as before.
- A delegation lasts at most `authz.MaxLifetime`, 90 days: `POST /v1/authz/grants` with a later `expires_at` is a 400.
- sdk: `MachineTokens.Token` no longer holds every caller while it renews a token. While the token in hand has not expired, one caller asks ward and the others get that token at once; after a failed renewal ward is asked again at most every five seconds. Callers without an unexpired token share one request.
- Access tokens are verified once per request on the delegation API: the organization comes from the same verification, and the verifier of each app is reused across requests.
- Documented every exported name of `authz`.
- Integration tests wait for PostgreSQL to report a lock wait instead of sleeping, and tests use `errors.AsType`.

### Fixed

- A session that ended between authenticating a token and the delegation API reading it is a 401, not a 503.
- The `authz` client and server drain what is left of a response body before closing it, so the connection can be reused; so does the SDK's token request.

## [0.18.2] - 2026-12-20

Released as `v0.18.2`.

### Changed

- Requires writ v0.3.0 and writ/writsql v0.3.0. A unit of work is `writsql.CommitTo` over any transactor, so ward's own copy of that layer for other transactors is gone. Nothing else changes.

## [0.18.1] - 2026-12-20

Released as `v0.18.1`.

### Changed

- Requires writ v0.2.0 and writ/writsql v0.2.0. A unit of work is `writsql.CommitTo` with the unit's `writsql.Sink`, joins any layer that collects events (`writ.Collecting`), and commands log with `writ.Log` and `writ.RefusedWhen`, in place of ward's own versions of each. Nothing else changes.

## [0.18.0] - 2026-12-20

Released as `v0.18.0`.

### Changed

- The application layer runs on [writ](https://github.com/luminyra/writ) v0.1.0. Every change the operator and apps' backends make, to apps, mail templates, secret keys, webhooks, users, organizations, roles and machines, is a writ command in a file of its own, in shared layers: an OpenTelemetry span and the `writ.call.duration` histogram by `writ.operation`, a log line (`debug` on success, `info` for a caller's mistake, `error` for a fault), validation and, but for apps, one transaction per command. The API and its errors are unchanged.
- Webhooks and NATS events come from domain events (`user.Changed`, `machine.Changed`, `session.Ended`, `session.PushTokensChanged`) that the repositories raise, staged by a unit of work, `usecase.Unit`, together and in the order they were raised, in the transaction of the change, through `webhook.Mapper`. What receivers get is unchanged: the same subjects, bodies, headers, keys and IDs. The decorators of `internal/adapter/webhook` that wrote the outbox themselves are gone; `internal/adapter/changes` raises the events instead.
- Requires writ v0.1.0 and writ/otelwrit v0.1.0.

## [0.17.0] - 2026-12-20

Released as `v0.17.0`.

### Added

- `/oauth2/authorize` takes `provider`, the ID of one of the app's identity providers: a browser that is not signed on goes straight to that provider instead of ward's login page, so that an app with sign-in screens of its own can offer its providers there. An unknown provider, one that does not work in the browser, `prompt=none` or `link` fall back to the usual behaviour.

## [0.16.0] - 2026-12-18

Released as `v0.16.0`.

### Added

- Machines: principals of an app that are not people, such as AI agents, bots and executors. `ward.machine.v1.MachineService` lets the app's backend create, list, read, update, disable, enable and delete them, register and remove their public keys (P-256, Ed25519 or RSA, PEM or JWK, up to 10 each, with optional expiry, identified by their RFC 7638 thumbprint), make one-time enrollment codes and read their events; a signed-in user lists, disables and deletes the machines they own and removes their keys; `POST /v1/machines:enroll` registers a key with a code. Deleting a user deletes the machines they own.
- A machine gets an access token of its app by the client credentials grant of `/oauth2/token` with `private_key_jwt` (RFC 7523): no secret is stored, each assertion is used once, and there are no refresh tokens. The token's `sub` is the machine's ID, `machine_` and a UUID, and it carries `principal_type: machine`, `client_id`, `machine_kind`, `device_id` (the key), `owner_id`, `roles`, `org_id`, `org_roles` and `scope`, without `sid`. ward's user API refuses it. Discovery lists `private_key_jwt` and its algorithms.
- Events `machine.created`, `machine.updated` (including disabling and enabling) and `machine.deleted`, by webhook and over NATS, keyed by the machine's ID.
- Settings `machines.token_ttl` (`15m`), `machines.enrollment_ttl` (`1h`) and `rate_limits.machine_tokens` (`120/1h burst=30`).
- Errors `MACHINE_NOT_FOUND`, `MACHINE_KEY_NOT_FOUND`, `MACHINE_KEY_EXISTS`, `MACHINE_KEY_LIMIT` and `INVALID_ENROLLMENT_CODE`.
- WeChat login: an app's provider may be of `kind` `wechat`, with a website app of the WeChat Open Platform (`wechat.openAppId`, QR code by `snsapi_login`) and an Official Account (`wechat.mpAppId`, `snsapi_userinfo` or `snsapi_base` as `wechat.mpScope`) whose AppSecrets `:setIdentityProvider` takes as `wechatOpenSecret` and `wechatMpSecret`. The login page uses the Official Account inside WeChat's browser and the QR code elsewhere. ward keeps a WeChat user by their unionid, or their openid in the app without one, under the issuer `https://open.weixin.qq.com`, and records their openid in each WeChat app. With `wechat.signUp` the page offers a WeChat user whom no account knows a new account without an address, with a made-up `wx_` username. WeChat's `errcode` answers, its timeouts and a missing unionid of a provider with both apps are reported as `IDENTITY_PROVIDER_UNAVAILABLE` or `IDENTITY_REFUSED`.
- `GET /v1/users/{user_id}/identities` (`UserService.ListUserIdentities`) lets an app's backend read the providers' accounts of a user, with a WeChat user's `unionId` and `openIds` by AppID, for WeChat Pay; `/v1/me/identities` gives them too.
- `POST /v1/apps/{app_id}/users/{user_id}/identities` (`UserAdminService.ImportIdentity`) and `identities` of `CreateUser` connect a moved user to an OpenID Provider's `subject`, or to a WeChat `unionId` and `openIds`; `GET` the same path lists them.
- Settings `wechat.open_url`, `wechat.api_url` (WeChat's own when empty) and `wechat.timeout` (`5s`).
- `cmd/wechat-fake` and `internal/adapter/wechat/wechattest`: a fake of WeChat's sign-in for development and tests.
- The table `identity_openids` and the column `identity_flows.variant`, in `0001_init`.

### Changed

- Requires api v0.4.0, event v0.2.0, sdk v0.8.0, srv v0.8.1, memo v0.9.1 (with memo nats/v0.3.0 and redis/v0.3.0), ioc v0.3.1, seal v0.9.0, hail v0.8.1, cask v0.6.0, trans v0.7.0, trans/rpc v0.7.0, trans/rest v0.6.0 and obs/telemetry v0.8.0.

## [sdk 0.8.0] - 2026-12-18

Released as `sdk/v0.8.0`.

### Added

- sdk: `App.Machines`; `MachineTokens`, a token source of a machine that renews before expiry; `EnrollMachine`, `GenerateMachineKey`, `MarshalMachineKey`, `ParseMachineKey`, `PublicKeyPEM` and `MachineKeyID`; `Identity.IsMachine`, `IsMachineID`, `Identity.MachineKind` and `Identity.OwnerID`; `Events.Machine`.
- sdk: `App.WeChatOpenID`.
- sdk: `Verifier.Authenticate` reads a gateway's signed `Identity-*` headers from a gRPC call's metadata, as `AuthenticateRequest` does from HTTP, so services behind quay or pier need no authenticator of their own; `MetadataCarrier` is a `pass.Carrier` over gRPC metadata, and `GatewayHeaders` lists the headers for an HTTP-to-gRPC gateway to forward.

sdk requires api v0.4.0, event v0.2.0, seal v0.9.0, hail v0.8.1 and trans/rpc v0.7.0.

## [api 0.4.0] - 2026-12-18

Released as `api/v0.4.0`.

### Added

- api: `ward.machine.v1.MachineService` for an app's machines and their keys, enrollment codes and events; `UserService.ListUserIdentities`, `UserAdminService.ImportIdentity` and `ListAppUserIdentities`, and `identities` of `CreateUser`; the `wechat` kind of an identity provider with its `WeChatApps` and AppSecrets; a WeChat user's `union_id` and `open_ids` among a user's identities; the machine events in `api/event`.
- api requires event v0.2.0, trans/rest v0.6.0 and trans/proto v0.3.4.

## [event 0.2.0] - 2026-12-18

Released as `event/v0.2.0`.

### Added

- event: the machine types, `MachineData`, `Machine`, `MachinePrefix` and `IsMachine`.

## [0.15.0] - 2026-12-16

Released as `v0.15.0`.

### Added

- `[identity]`: ward's service identity from seal/workload. Both listeners serve mutual TLS with its certificate, and the calling service, from its certificate or a service token in `Service-Authorization`, is known to every call. With it, only coffer and atoll may call `/v1/authz/`.
- Service tokens: `[services]` lists the platform's services, with the SHA-256 of their secrets, that the token endpoint issues short-lived tokens to by the client credentials grant, with the service called as audience and the service's SPIFFE ID as subject. Discovery advertises `client_credentials` when there are any.
- `coffer_origin` accepts `disc:///coffer`, and ward calls Coffer with a span, retries, a breaker and, with `[identity]`, mutual TLS and its own service token.
- `http.announce` registers the HTTP listener in Consul as `ward-http`.
- authz: `NewClientWith` takes the HTTP client that secures the calls, and `NewHandler` admits only the named calling services.

## [0.14.0] - 2026-12-16

Released as `v0.14.0`.

### Added

- `[discovery]` registers ward's gRPC address in Consul while it is ready and withdraws it before draining, so that its callers reach it as `disc:///ward`; requires disc consul/v0.5.0.

## [sdk 0.7.0] - 2026-12-16

Released as `sdk/v0.7.0`.

### Added

- sdk: `Connect` dials ward through `github.com/luminyra/trans/rpc` with its `ClientOptions`: a `disc:///ward` address with a discoverer, balanced round robin, and the interceptors and stats handlers of `obs/oteltrans.Client` for tracing, deadlines, retries and a breaker.

### Changed

- sdk: `Dial` goes through `Connect`, so it balances round robin over the addresses a target resolves to instead of picking the first.

## [0.13.0] - 2026-12-16

Released as `v0.13.0`.

- **Breaking:** the configuration file is TOML. `deploy/ward.yaml` is now `deploy/ward.toml`, `deploy/dev.sh` writes `ward.local.toml`, and the Consul key holds TOML too. Convert a YAML file key for key: sections become tables such as `[database]`, `tokens.signing_keys` is a multi-line string (`'''...'''`), and each operator webhook is a `[[webhooks]]` table at the end of the file. Environment variables and flags are unchanged.
- Requires sdk v0.6.0, seal v0.7.0, conf v0.5.0, cask v0.5.0, sl v0.7.0, srv v0.7.0, dove nats/v0.7.0, outbox/v0.4.0, smtp/v0.3.0, obs/telemetry v0.7.0 and resil/redis v0.2.0.

## [sdk 0.6.0] - 2026-12-16

Released as `sdk/v0.6.0`.

- **Breaking:** `VerifierConfig` and `ClientConfig` carry `toml` tags instead of `yaml` tags, for configuration files in TOML; requires seal v0.7.0.

## [0.12.0] - 2026-12-15

Released as `v0.12.0`.

- Webhook and text message deliveries are traced and measured with obs/otelhail: each attempt is a client span in the trace that queued it (text messages now store that trace too), with `hail.events`, `hail.attempt.duration` and `hail.event.age`. The `webhook.Traced` dove bridge is removed.
- Hourly housekeeping is a span of its own and is counted and timed with obs/oteltick.
- NATS is opened with dove/nats `Connect`; requires sdk v0.5.0, api v0.3.1, seal v0.6.0, memo v0.7.0, tick v0.3.0 and cask v0.4.1.

## [sdk 0.5.0, api 0.3.1] - 2026-12-15

Released as `sdk/v0.5.0`, `api/v0.3.1`.

- sdk requires seal v0.6.0, hail v0.7.0, dove v0.5.0 and api v0.3.1; api requires trans v0.6.0, trans/proto v0.3.3 and trans/rest v0.4.0. No API changes.

## [0.11.0] - 2026-12-15

Released as `v0.11.0`.

- Added opt-in online delegation decisions, live principal checks and revocable grants for Coffer. Set coffer_origin to enable /v1/authz/. `0001_init.sql` now creates ward_delegations.

## [0.10.0] - 2026-12-15

Released as `v0.10.0`.

### Changed

- Requires hail v0.7.0. The `webhooks` and `text_messages` tables in `0001_init` create `dead_letter_pending` in `CREATE TABLE`, as hail's `Schema` now does; recreate the database.

## [0.9.0] - 2026-12-15

Released as `v0.9.0`.

### Changed

- **Breaking:** the migrations are squashed into one, `0001_init`, which creates the current schema. Until 1.0 it changes in place instead of gaining new migrations. A database made by an earlier version fails cask's checksum check: drop and recreate it.

## [0.8.0] - 2026-12-15

Released as `v0.8.0`.

- Scope invalidations by nats.subject_prefix or redis.prefix (default ward:). Update ACLs before rollout. Log NATS permission failures and share a deadline-aware Redis client with the limiter. Subscribe in the background.

- Use only the verified audience of an expired logout hint and ask for confirmation. An expired hint cannot revoke a session by ID.

- Limit verified token lookups by subject and invalid tokens by IP. Exempt preflights and allowed origins. Sign tokens within the session transaction and coalesce discovery requests. Isolate verification timestamps, reject breach API redirects and warn on webhook purge failures. Migration 0025 updates both hail queues.

## [0.7.0] - 2026-12-15

- Invalidate app, secret-key and origin caches across replicas through NATS or Redis. Grant the cache subjects or channels publish and subscribe permissions. Local TTLs remain the fallback.

## [sdk 0.4.2] - 2026-12-15

### Added

- `sdk`: `VerifierConfig.JWKSURL` (`jwks_url`) fetches ward's keys from another address than `<issuer>/.well-known/jwks.json`, such as ward's inside the cluster, without rewriting requests in the key-set client. An invalid URL fails `NewVerifier`.

### Documentation

- `sdk`: `GatewaySecrets` are base64, standard or URL-safe, padded or not, of at least 32 bytes, and the decoded bytes are the HMAC key: the same string as quay's (v0.4.0) and pier's `auth.identity.secret`.

## [sdk 0.4.1] - 2026-12-15

### Security

- `sdk` requires golang.org/x/net v0.64.0, which fixes GO-2026-7051, excessive CPU in IDNA processing, which the verifier's key fetch can reach.

## [0.6.0] - 2026-12-15

Released as `v0.6.0`, `event/v0.1.0`, `api/v0.3.0` and `sdk/v0.4.0`. Migration 0024 moves each app's webhook to the new table of webhooks: stop every 0.5 instance before the new one starts.

### Added

- An app has several webhooks, up to 20, each with a URL, a description, the event types it takes (exact, or a prefix ending in `*`), and a switch to turn it off: `POST`, `GET`, `PATCH` and `DELETE /v1/apps/{app_id}/webhooks[/{webhook_id}]`, and `:rotateSecret`, after which the old secret signs too for 24 hours. Every copy of an event has the same `Webhook-Id`. Each webhook is delivered apart from the others.
- The operator's webhooks in the configuration, under `webhooks`, for the events of the apps they name or of every app, each with several secrets.
- With `nats.url`, every event is published to NATS JetStream too, through an outbox in the database, at least once: on `<nats.subject_prefix>.<type>` (`ward.events.session.ended`), with the webhook's body, the event's ID as the message ID, and `Ward-Event-Type` and `Ward-App-Id` headers. ward creates the stream, `WARD_EVENTS`, when it is missing.
- The configuration is read from a Consul key (`WARD_CONSUL_KEY`, `WARD_CONSUL_ADDR`, `WARD_CONSUL_TOKEN`), the file that `-config` or `WARD_CONFIG` names, and `WARD_` variables, a secret also from a `_FILE`, and reloads on `SIGHUP` and when the Consul key changes: `admin_token` and `webhooks` take effect at once, other settings at the next restart.
- `github.com/luminyra/ward/event` (`event/v0.1.0`), a module without dependencies, holds the event types, with `Type.Matches`, `Types`, `Subject` and the header names. `api/event` keeps its names as aliases.
- `sdk` (`sdk/v0.4.0`) serves several apps: `ClientConfig.SecretKeys` by app ID and `Client.App`; `PushTargets` and `UnregisterPushToken`; `NewVerifier(VerifierConfig)` with several audiences, `at+jwt` required and the gateway's signed `Identity-*` headers; `IdentityOf`, `Identity.Pass` and `IdentityFromPass`, one mapping between claims and `seal/pass`; `Webhook` with `Secrets` and `AppSecrets`; `Events`, `NewConsumer` and `Subjects` for the events over NATS.

### Changed

- **Breaking:** `POST /v1/apps/{app_id}:setWebhook` and `App.webhook_url` are removed; the app's webhook becomes the first of its webhooks, with its URL, its secret and every type.
- **Breaking:** a `${` in the configuration file is now replaced by a variable's value; write `$${` for a literal one.
- Authenticator secrets are sealed with `seal/safe`, which reads what ward sealed before.
- The request log masks `id_token_hint` and `login_hint` through its own configuration, leaving `sl.SecretKeys` as it is.
- Compose runs PostgreSQL 18 and NATS 2.12. A PostgreSQL 16 volume must be upgraded before PostgreSQL 18 starts on it.

### Dependencies

- Requires seal v0.4.0, hail v0.5.0, dove v0.4.0, dove `outbox` v0.3.0 and `nats` v0.4.0, conf `consul` v0.3.0, obs `oteldove` v0.2.0, sl v0.5.0, and trans `rpc` v0.5.0 in `sdk`.

## [0.5.0] - 2026-12-15

Released as `v0.5.0`, `api/v0.2.0` and `sdk/v0.3.0`. No migration.

### Added

- A `session.push_tokens_changed` webhook follows every change to the push tokens of an open session, with the providers it has left, so that what caches `pushTargets` reads them again. `api/event` has `PushTokensData` and `Webhook` of `sdk` takes `PushTokensChanged`.
- Metrics of the app, secret key, origin and rejected token caches (`cache_*`), of each rate limit's decisions and counter store failures (`resil_calls_total`, `resil_store_errors_total`), and of the Go runtime (`go_*`).
- `telemetry.otlp_logs` sends log records to the OTLP collector as well, linked to their traces.

### Dependencies

- Requires memo v0.4.0, obs `telemetry` v0.6.0, `otelmemo` v0.2.0 and `otelresil` v0.2.0.

## [sdk 0.2.0] - 2026-12-15

### Changed

- **Breaking:** the package of `sdk` is named `ward` rather than `sdk`, so that calls read `ward.Dial` and `ward.NewVerifier`. Its path is unchanged: import it as `ward "github.com/luminyra/ward/sdk"`. Its errors start with `ward:`.

### Added

- `sdk`: `RequireRole` and `RequireOrganizationRole` guard `net/http` handlers, `Authorize` lets trans methods declare roles as `role:` scopes, and `Identity` has `HasRole` and `HasOrganizationRole`.

## [0.4.0] - 2026-12-15

Released as `v0.4.0`, `api/v0.1.0` and `sdk/v0.1.0`.

Upgrading from 0.3 needs every instance stopped before the new one starts: the migration drops the columns that 0.3 reads users from.

### Added

- `sdk`, a module of its own, for the backends of apps: `NewVerifier` and `FromContext` verify access tokens and say who is calling, `Webhook` verifies and decodes ward's webhooks, and `Dial` calls the API with a secret key.
- `api`, a module of its own, holds the protocol: the generated Go, at the same import paths as before, and `api/event`, the types of the webhooks.
- `redis.url` counts the rate limits that instances share in Redis, or a server that speaks its protocol, in place of PostgreSQL. ward serves without it, each instance counting on its own while it does not answer.
- An internal listener, `internal.addr` (`:9100`), serves `/metrics` for Prometheus, `/livez` and `/readyz`; `internal.disabled` turns it off. `telemetry.prometheus` had no effect before, as ward served the metrics nowhere.
- `access_log: false` logs only the requests ward fails to serve.
- ward is an OpenID Provider: apps sign users in at its login page with the authorization code flow and PKCE, and share a single sign-on within a pool. `/.well-known/openid-configuration`, `/oauth2/authorize`, `token`, `userinfo`, `revoke`, `logout` and `jwks.json`. `AppService.SetRedirectURIs` (`POST /v1/apps/{app_id}:setRedirectURIs`) registers where an app's users may be sent back, apps have `redirect_uris` and `post_logout_redirect_uris`, and `Session` has `single_sign_on`. ID tokens are signed with keys derived from `tokens.signing_keys`, apart from those of access tokens.
- ward's login page signs users in with other OpenID Providers, such as Google and Apple: `AppService.SetIdentityProvider` and `RemoveIdentityProvider` (`POST /v1/apps/{app_id}:setIdentityProvider`, `:removeIdentityProvider`), apps have `identity_providers`, and `<issuer>/oauth2/callback` is the redirect URI to register with each. A new person with a verified address gets an account; an account that has the address is connected only after its owner signs in to it and says yes. `link` on the authorization request connects a provider to the signed-in user. `ResetFactors` disconnects a user's providers. `AccountService.ListIdentities` and `DeleteIdentity` (`/v1/me/identities`) manage them, with the `identity_linked` and `identity_removed` emails and security events, and the errors `IDENTITY_NOT_FOUND`, `IDENTITY_TAKEN`, `IDENTITY_LIMIT`, `IDENTITY_REFUSED`, `IDENTITY_PROVIDER_NOT_FOUND` and `IDENTITY_PROVIDER_UNAVAILABLE`.
- A session got by trading a code with a secret key is refreshed with the key only; without it `Refresh` and the token endpoint answer `CLIENT_AUTHENTICATION_REQUIRED` (`invalid_client`).
- Organizations and roles: `AccessService` (`/v1/organizations…`, `/v1/users/{user_id}:setRoles`, `/v1/users/{user_id}/access`, `/v1/me/organizations`) lets an app's backend give users roles in the app and in organizations of its pool. Access tokens carry `roles`, and `org_id` with `org_roles` after `Refresh` with an `organization_id` (`organization` at `/oauth2/token`). ID tokens carry `roles`. New errors `ORGANIZATION_NOT_FOUND` and `NOT_A_MEMBER`.
- Hosted account pages beside the login page: `/oauth2/signup`, `forgot-password`, `reset-password`, `verify-email` and `confirm-email`. An app with redirect URIs and no email link of its own gets emails that open them.
- Passkeys: `AppService.SetPasskeys` (`POST /v1/apps/{app_id}:setPasskeys`) names the domain an app's passkeys belong to, and optionally their origins; apps have `passkey_rp_id` and `passkey_origins`. `SessionService.BeginPasskey` and `SignInWithPasskey` (`/v1/sessions:beginPasskey`, `:signInWithPasskey`) sign in with one, without identifier, password or second factor, and `AccountService.ListPasskeys`, `BeginPasskeyRegistration`, `CreatePasskey` and `DeletePasskey` manage them. ES256, EdDSA and RS256 keys of up to 4096 bits are taken. `ResetFactors` removes a user's passkeys too.
- The `passkey_added` and `passkey_removed` emails and security events, and the errors `INVALID_PASSKEY`, `PASSKEY_NOT_FOUND`, `PASSKEY_EXISTS` and `PASSKEY_LIMIT`.
- Two-factor authentication with authenticator apps (TOTP) and recovery codes: `AccountService.GetFactors`, `EnrollTotp`, `ConfirmTotp`, `DisableTotp` and `RegenerateRecoveryCodes` (`/v1/me/factors`, `/v1/me:enrollTotp` and so on), and `UserAdminService.ResetFactors` for users who lost both. For an account with it on, `Login` and `SignInWithCode` answer with `second_factor` in place of tokens, which `SessionService.VerifyFactor` (`POST /v1/sessions:verifyFactor`) finishes. Turning it on ends the user's other sessions (`two_factor_enabled`), and `rate_limits.factors` bounds entries.
- `factors.encryption_keys`, which encrypt authenticator secrets; without one, authenticators cannot be turned on.
- The `two_factor_enabled` and `two_factor_disabled` emails; the `totp_enabled`, `totp_disabled`, `recovery_codes_regenerated`, `recovery_code_used`, `factor_rejected` and `factors_reset` security events; and the errors `SIGN_IN_EXPIRED`, `TWO_FACTOR_UNAVAILABLE`, `TWO_FACTOR_ALREADY_ON`, `TWO_FACTOR_OFF` and `PHONE_NOT_VERIFIED`.
- Sign-in by one-time code: `SessionService.SendCode` (`POST /v1/sessions:sendCode`) mails or texts a six-digit code, and `SignInWithCode` (`POST /v1/sessions:signInWithCode`) trades it for tokens, making a verified account without a password on the first sign-in. `AppService.SetSignIn` (`POST /v1/apps/{app_id}:setSignIn`) sets whether an app signs in by `password`, `code` or both; apps have a `sign_in`, `password` by default.
- The first code entered for an account on which nothing was proven removes its password, ends its sessions (`password_removed`) and voids its emailed links, and an account with an unverified address can add no phone number (`EMAIL_NOT_VERIFIED`), so that nobody keeps access to an account they made with someone else's address. An unproven address or number beside a proven one does not sign in by code.
- Limits on entries of codes (`rate_limits.codes`), which bound guessing, and on texts per client address, user and app (`rate_limits.texts`).
- A number is changed only in an app that signs in by code, and the change is mailed to the account and texted to the number it left (`sms.notice`, the `phone_changed` email).
- An app signs up only kinds that one of its sign-in methods can sign up (`SIGN_UP_NEEDS_METHOD`), and `Register` fails with `SIGN_IN_METHOD_OFF` without the password method.
- Texts: with `sms.url` and `sms.secret`, ward posts each code for a phone number to your endpoint as a signed Standard Webhooks request. Apps can then sign users up by `phone`, and `AccountService.ChangePhone` and `ConfirmPhoneChange` (`POST /v1/me:changePhone`, `:confirmPhoneChange`) let signed-in users add or change their number.
- Accounts without a password set one with `ChangePassword` and an empty `current_password`, and confirm sensitive changes by having signed in within the last 10 minutes; a session started on an earlier single sign-on counts from that sign-in.
- The `verification_code` email, with `{{.Code}}` and `{{.CodeMinutes}}`; the `phone_changed` and `password_removed` security events; and the errors `INVALID_CODE`, `SIGN_IN_METHOD_OFF`, `TEXTS_UNAVAILABLE` and `REAUTHENTICATION_REQUIRED`.
- User pools: apps that share a pool share its accounts. `CreateApp` takes `share_users_with`, the ID of an app whose pool the new one joins, and apps have a `pool_id`.
- Usernames and phone numbers next to email addresses. Users have `username`, `phone` and `phone_verified`; `AccountService.SetUsername` (`POST /v1/me:setUsername`) sets the caller's username; `UserAdminService.CreateUser` takes any of the three; `RegisterRequest` takes a `username` instead of an `email`.
- `AppService.SetSignUp` (`POST /v1/apps/{app_id}:setSignUp`) sets whether new users of an app sign up with an email address, a username or either. Apps have a `sign_up`, `email` by default.
- Access tokens carry `preferred_username`, `phone_number` and `phone_number_verified`, and webhooks `username`, `phone` and `phoneVerified`.
- `Session` has the `app_id` it was started in.
- The `username_changed` security event, and the errors `USERNAME_TAKEN` and `PHONE_TAKEN`.
- `CreateUser` needs a `password_hash` for a user with a username alone, who would have no way to sign in.
- A new username or email address that equals the password is refused with `EQUALS_PASSWORD`, and the limit on sign-in attempts counts per account, whichever of its identifiers is typed.

### Changed

- An origin whose host holds anything but letters, digits, hyphens, dots, underscores and colons, such as two origins written with a comma between them, is refused.
- A custom email subject may no longer hold `{{.Link}}`, which logs would record.
- **Breaking:** `LoginRequest` takes `identifier`, an email address, username or phone number, instead of `email`, and `ListUsersRequest` filters by `identifier` instead of `email`.
- Access tokens of an account without an address have no `email` or `email_verified` claim.
- Users belong to a pool rather than an app. `GET /v1/me/sessions` lists the sessions of every app of the pool, ending all sessions ends them all, and each app's webhook hears of every change to the pool's users. Login policies and push targets remain per app.
- Deleting an app keeps its users while another app shares them.
- A sign-in that fails says "Wrong account or password." and the password rule `PASSWORD_EQUALS_EMAIL` is now `PASSWORD_EQUALS_IDENTIFIER`.

## [0.3.0] - 2026-12-14

Released as `v0.3.0`.

### Added

- Languages: errors, validation messages and ward's emails come in English or Simplified Chinese, as the request's `Accept-Language` header or `accept-language` metadata asks. An app's own email templates are sent as written.
- Webhooks: `AppService.SetWebhook` sets where ward posts `user.created`, `user.updated` and `user.deleted`, signed as Standard Webhooks describes and retried for about three days. Apps have a `webhook_url`.
- `UserAdminService.CreateUser` creates a user, without mail, optionally with an Argon2id or bcrypt password hash from another system, which ward replaces at the first sign-in. It refuses a taken address with `EMAIL_TAKEN`.
- The `created` security event, for accounts the operator creates.
- Devices: `SessionService.Login` takes an optional `device` with a client-generated `device_id`, `platform` (`ios`, `android`, `macos`, `windows`, `web` or `other`), `name`, `model` and `app_version`. Sessions keep it, `AccountService.ListSessions` shows it with the session's `push_providers`, and access tokens carry `device_id` and `platform` claims next to `sid`. A sign-in with the `device_id` of an open session ends that session. Clients that send no device sign in as before.
- Login policies: `AppService.SetLoginPolicy` sets, per app, what a sign-in does on a platform where the user has open sessions, `allow`, `replace` or `reject`, and an optional `max_sessions`, beyond which the least recently used sessions end. A rejected sign-in fails with 409 `ALREADY_SIGNED_IN` and is recorded as the security event `sign_in_rejected`. Apps have a `login_policy`.
- Push tokens: `AccountService.SetPushToken` (`POST /v1/me:setPushToken`) sets or clears the APNs, APNs VoIP, FCM or WNS tokens of the calling session, one of each; `UserService.ListPushTargets` (`GET /v1/users/{user_id}/pushTargets`) gives an app's backend the tokens of a user's open sessions, and `UserService.UnregisterPushToken` (`POST /v1/users:unregisterPushToken`) clears one its provider no longer accepts. Ending a session drops its tokens.
- The `session.ended` webhook, staged in the transaction that ends a session, with the session, user and device and why it ended: `logout`, `revoked`, `replaced`, `session_limit`, `password_changed`, `password_reset`, `user_disabled`, `user_deleted`, `token_reused` or `expired`. Housekeeping now ends expired sessions hourly to tell of them.

### Changed

- Revoking a session that has expired answers `SESSION_NOT_FOUND`, as it is no longer listed, and ending all of a user's sessions leaves the expired ones for housekeeping to end as `expired`.
- Deleting a user, by the operator or themselves, ends their sessions first, so that each is told of before `user.deleted`.
- Webhooks are queued and sent by [hail](https://github.com/luminyra/hail) instead of ward's own queue. Receivers see the same event types, payloads and `Webhook-Id`, `Webhook-Timestamp` and `Webhook-Signature` headers, with `User-Agent: ward`, the same 10 seconds to answer and the same retries, now also honoring a longer `Retry-After`, and a backend that accepts none of a round is left alone for longer after each such round in a row. ward still dials whatever address a webhook URL leads to, private ones included, as only the operator sets them. Deleting an app drops the webhooks it had yet to be sent.
- The limits per account, `rate_limits.login` and `rate_limits.mail`, are counted by resil's `SharedLimiter` instead of a token bucket in ward: `burst` calls in the time the burst takes to come back (`burst` over `rate` periods), estimated from two fixed windows. The defaults allow the same calls at once and on average, such as 10 sign-in attempts an hour and 3 emails in 36 minutes, but a spent burst now comes back whole a window later rather than one call at a time. While the database cannot be reached, each instance counts on its own and logs a warning, where the call failed before. The configuration is unchanged.
- Internal: refresh tokens, emailed link tokens and the timing floor of failed sign-ins come from seal (`GenerateOpaqueToken`, `HashOpaqueToken`, `TimingFloor`) instead of `pkg/token` and `pkg/timing`, which are gone. Tokens and their stored SHA-256 digests are as before, so stored sessions and links stay valid.

### Upgrading

- Migrations 0012 and 0013 run at startup. 0012 adds the webhook columns and a queue of webhooks; ward needs to reach the webhook URLs that apps set. 0013 adds the device, push tokens and end reason of sessions and the login policy of apps, and marks sessions that had already expired as ended, without telling of them.
- While instances of 0.2.0 still run beside new ones, the sessions they end or clean up send no `session.ended`.
- A webhook receiver is sent `session.ended` as well as the `user.*` types: answer 2xx to types you do not handle, or ward retries them for about three days.
- Migration 0014 drops the webhook queue of 0012 and the rate limit counts of 0008, and creates hail's `webhooks` and `webhooks_leases` and resil's `rate_limits` tables. Webhooks still queued are not sent, and every account starts with its whole budget. Stop every older instance before it runs.

### Dependencies

- Requires hail v0.1.0, resil v0.5.0 (`SharedLimiter`, `SQLCounterStore`), seal v0.3.0 (`GenerateOpaqueToken`, `HashOpaqueToken`, `TimingFloor`), trans v0.5.0 and glot v0.1.0.

## [0.2.0] - 2026-12-14

### Added

- Signed-in users manage their own account with their access token, through the new `ward.account.v1.AccountService` (`/v1/me…`): read and rename their profile, change their password or email address, list and revoke their sessions, and delete their account.
- `UserService.ConfirmEmailChange` completes a change of address from the mailed link, and `UserService.GetUser` lets an app's backend read one of its users.
- `ward.user.v1.UserAdminService`: the operator lists, reads, disables, enables and deletes an app's users.
- `AppService.RenameApp` and `AppService.DeleteApp`.
- With `passwords.breach_check_url` set, new passwords known from data breaches are refused, checked with a range API such as Have I Been Pwned's, which sees only the first five characters of their SHA-1 hash.
- Apps can word their own emails, in any language: `AppService.ListMailTemplates`, `SetMailTemplate` and `ResetMailTemplate`.
- Apps have a `change_email_url`, set with `SetEmailLinks`. Users can change their address only when it is set.
- Mail for a requested and a completed change of address, and for a deleted account.
- Sessions record when they were last used, and from which address and User-Agent. Backends report their user's with `X-Ward-Client-IP` and `X-Ward-Client-User-Agent`.
- Security events: sign-ins and failures, password and address changes, revocations, disabling and more, read with `GET /v1/me/events` and `UserAdminService.ListUserEvents`, and kept for `events.retention`, 90 days by default.

### Changed

- A failed sign-in takes at least 250ms, whether or not the address is registered.
- The limits on sign-in attempts and mail per account are counted in the database, so they hold across instances. Before, each instance allowed them in full. `rate_limits.max_keys` now bounds only the client addresses.
- Browsers may now send `Authorization` with a user's access token; CORS preflights allow the header. A browser request with any other credential is refused with `CREDENTIAL_NOT_ALLOWED`.
- A bearer token shaped like a JWT is read as a user's access token. A rejected one answers `INVALID_ACCESS_TOKEN`.
- `SetEmailLinks` replaces all three links, so a call that omits `changeEmailUrl` unsets it.
- A password reset now also voids the user's other mailed links.
- The notice of a changed password no longer says that it was reset.

### Upgrading

- ward applies migrations `0007_self_service`, `0008_rate_limits`, `0009_activity`, `0010_mail_templates` and `0011_indexes` at startup. The last one rebuilds indexes, which blocks writes to sessions and users while it runs.
- To let users change their address, set `changeEmailUrl` with `SetEmailLinks`, together with the other two links.

## [0.1.2] - 2026-12-14

### Fixed

- A sign-in that was checking the old password while a password reset committed could leave a session that the reset did not end. If the stored hash was outdated, the sign-in could also write the old password back over the new one. A session is now stored only if the password that matched is still the user's, under a lock that a reset also takes.
- How long a password reset request or a verification resend took told whether the address was registered. Both now take at least 250ms.
- A browser's `refresh` or `logout` request that spelled the field `refresh_token` while the cookie was also present was refused, and a session response that the cookie handling could not read was passed on with the refresh token in it. It now answers 500 instead.

### Changed

- Internal: the command and query buses and `pkg/usecase` are gone. Each of `apps`, `accounts` and `sessions` is one service, and the services ask for the per-account rate limits themselves, once a request is known to reach an account, instead of the RPC middleware repeating their validation. The HTTP and gRPC APIs and the configuration are unchanged.

## [0.1.1] - 2026-12-14

### Changed

- Requires trans `rest` v0.2.1 and `proto` v0.3.1, and `obs/oteltrans` v0.1.1. They fix a kept-alive connection spoiled by a rejected client stream; ward has no client-streaming method.

## [0.1.0] - 2026-12-14

The first release. It replaces the unreleased design built around tenants,
roles, OAuth client credentials and NATS with a service that signs in the end
users of apps.

### Added

- Apps, each with its own pool of end users, managed by the operator through an admin API authenticated with the configured `admin_token`. App IDs are UUIDs.
- Apps, secret keys and origin checks cached in memory to identify callers without a query, answers that nothing was found included, for `auth_cache.ttl` (30 seconds), and secret keys for `auth_cache.secret_key_ttl` (5 seconds). Changes apply at once on the instance that makes them and within the TTL on the others.
- Two ways to call ward: from a browser that names its app in `X-Ward-App` and is held to the app's allowed origins, or from a backend that authenticates with one of the app's `sk_` secret keys and reports the end user's address in `X-Ward-Client-IP`.
- Sign-up that answers the same way for registered addresses and mails their owner a notice instead.
- Email verification and self-service password reset through one-time links to pages the app chooses. A reset ends every session of the user.
- Login, refresh and logout. Refresh tokens rotate on every use, and replaying a used one ends the session, unless it was replaced within `tokens.refresh_reuse_grace` (10 seconds; 0 turns it off), so that a retry after a lost response or tabs refreshing at once keep the session. Browsers keep the refresh token in an `HttpOnly`, `SameSite=Strict` `__Host-` cookie.
- RFC 9068 access tokens signed with ES256, EdDSA or RS256, with the app ID as audience and the user ID as subject, and their keys at `/.well-known/jwks.json`. Several keys may be configured for rotation.
- Mail staged in a transactional outbox and delivered over SMTP with STARTTLS, implicit TLS or, for local relays, neither. Mail, whose links carry live tokens, leaves the database as soon as it is sent: its outbox row is deleted then. Mail that can never be sent, such as a bounce from the server, is logged at `error` without its recipient or content and deleted too, and other delivery failures are retried until they pass.
- Rate limits per client address, and per account for sign-in and for mail, each configurable. An account counts twice: per account and client address, which soon stops one source, and per account alone, which stops many sources together; a stopped source spends nothing of the account's budget, so its owner is not locked out by one attacker. Client addresses count one by one for IPv4 and by their /64 prefix for IPv6. Email addresses count as one whatever their case or surrounding spaces. A request its handler refuses before looking up the account, such as one with a malformed address or a sign-up password the policy rejects, counts against no account, so request size never sets the size of a limiter key; a failed sign-in counts. Client addresses from trusted reverse proxies are read from `X-Forwarded-For`.
- Argon2id password hashing, upgraded on login when its parameters change, and SHA-256 digests for every stored token and key.
- gRPC services with HTTP/JSON bindings, health endpoints, and errors as `application/problem+json`.
- Hourly deletion of expired sessions and link tokens, and database migrations at startup.
- Configuration, secrets included, from one YAML file named by `-config`, with no environment variables. The startup log shows it under the file's keys with the secrets masked. Unknown keys, invalid values and missing settings stop ward at startup, all reported at once by key, and `ward -h` lists every setting.
- JSON or text logs with a record per HTTP request, per RPC call and per delivered email, each carrying its request's `trace_id` and calling `app.id`, and secrets masked by key. Request records log the client's address behind trusted proxies, durations are written as text, and only 5xx responses log above `info`.
- OpenTelemetry traces and metrics over OTLP/gRPC. A trace follows a request from HTTP through the RPC and its SQL statements to the delivery of the email it sends.
- A deadline on every call, 10 seconds unless the caller asks for less.
- A distroless, non-root image, Docker Compose deployment with an optional Mailpit and `make dev`, which writes fresh local secrets, for development, and end-to-end tests over HTTP and gRPC.

### Upgrading a development setup

Configurations and databases made from earlier drafts of this release need these changes:

- **Configuration.** `rate_limits.login` and `rate_limits.mail` each take two limits, `per_source` and `per_account`, instead of one; a single value now stops ward at startup with `rate_limits.login: want a table`. Move the old value to `per_source`. New settings: `tokens.refresh_reuse_grace`, `auth_cache.ttl`, `auth_cache.secret_key_ttl`, `auth_cache.capacity` and `smtp.local_name`. `deploy/ward.yaml` shows them all with their defaults.
- **Database.** Migration `0005_outbox_leases` upgrades the dove outbox tables to the relay's leases, retries and indexes, and `0006_session_reuse_grace` records when each refresh token was replaced. ward applies them at startup.
