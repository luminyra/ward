# ward/sdk

What a Go backend uses [ward](https://github.com/luminyra/ward) with, without ward's server: for one app, or for the many apps that a gateway such as pier or a service such as lark serves.

```sh
go get github.com/luminyra/ward/sdk/go
```

The package is named `ward`:

```go
import ward "github.com/luminyra/ward/sdk/go"
```

| To | Use |
|---|---|
| Verify the access tokens of one or more apps' users | `NewVerifier(VerifierConfig)`, `Verifier.HTTP`, `Verifier.Authenticate` for trans/rpc, `FromContext` |
| Trust the `Identity-*` headers a gateway signed | `VerifierConfig.GatewaySecrets`, `Verifier.AuthenticateRequest` (HTTP), `Verifier.Authenticate` (gRPC metadata), `Verifier.ReadIdentity` for dove headers, `MetadataCarrier`, `GatewayHeaders` |
| Map claims to who is calling | `IdentityOf`, `IdentityFromPass`, `Identity.Pass` |
| Let through who has a role | `RequireRole`, `RequireOrganizationRole`, `Authorize` for trans, `Identity.HasRole` |
| Tell machines from users | `Identity.IsMachine`, `IsMachineID`, `Identity.MachineKind`, `Identity.OwnerID` |
| Read a verified human user's identity and optional username or email | `UserFromContext`, `Identity.DisplayName` |
| Run as a machine, such as an AI agent | `GenerateMachineKey`, `EnrollMachine`, `NewMachineTokens(MachineConfig)`, `MarshalMachineKey`, `ParseMachineKey`, `MachineKeyID` |
| Manage machines from the backend | `App.Machines` (`ward.machine.v1.MachineService`) |
| Receive events | `Events` with `Webhook` (HTTP) or `Events.Dove`, `NewConsumer`, `Subjects` (NATS) |
| Find whom ward deleted without the service hearing of it, and delete what it keeps of them | [`leavers`](leavers): `Sweep`, `Args`, or `Checker` alone |
| Call ward with the apps' secret keys | `Dial`, `Connect`, `Client.App`, `ForEndUser`, `AsUser` |
| Show an app by its name and icon at ward | [`AppProfiles`](#names-and-icons-of-apps) |
| Let operators choose at run time which apps the service serves | [`apps`](apps): `Directory` for names and icons, `Directory.KeyAccess` for the ownership and read-only status of a secret key in one call, `Verifier` for the tokens of apps that come and go |
| Send push notifications | `Client.PushTargets`, `Client.UnregisterPushToken`, or the same on `App` |
| Charge a WeChat user with WeChat Pay | `App.WeChatOpenID`, their openid in a WeChat app, from the WeChat identities ward keeps |

The event types are in [`github.com/luminyra/ward/event`](../event), a module that needs the standard library and dove/envelope alone.

Signing users in needs none of it: ward is an OpenID Provider. See [using ward from an app](https://github.com/luminyra/ward#using-ward-from-an-app).

## Verify requests

```go
verifier, err := ward.NewVerifier(ward.VerifierConfig{
	Issuer: "https://auth.example.com",
	Apps:   []string{shopID, blogID}, // the audiences accepted
})
http.Handle("GET /orders", verifier.HTTP(orders)) // 401 without a valid token, 503 without ward's keys

func orders(w http.ResponseWriter, r *http.Request) {
	who, _ := ward.FromContext(r.Context()) // who.AppID, who.UserID, who.SessionID, who.DeviceID...
}
```

Only access tokens pass: the verifier requires the `at+jwt` type and takes ward's keys from `<issuer>/.well-known/jwks.json`, which holds no ID-token key. `JWKSURL` fetches them from another address instead, such as ward's inside the cluster (`http://ward.auth.svc:8080/.well-known/jwks.json`; a plain http URL other than loopback needs `JWKS.AllowHTTP`); the tokens' issuer must still be `Issuer`. `Verify(ctx, token)` returns the `Identity` of a token, `Authenticate(ctx, authorization)` fits `mw.Authenticate` of trans/rpc, and `AuthenticateRequest` makes the verifier a `seal.RequestAuthenticator`. `VerifierConfig` carries conf tags (`issuer`, `apps`, `jwks_url`, `jwks`, `leeway`, `gateway_secrets`).

`Identity` is built one way everywhere, by `pass.FromClaims` of [seal/pass](https://github.com/luminyra/seal) plus the user's address, number and username: `AppID` is the audience, `SessionID` the `sid`, `DeviceID` the `device_id` or else the `sid`, `Roles` and `OrganizationRoles` an array or a space-separated string. A claim of the wrong JSON type makes the token invalid.

## Names and icons of apps

A service that knows apps by their IDs shows them as they are at ward, without a secret key:

```go
profiles, err := ward.AppProfiles(ctx, httpClient, "https://auth.example.com", shopID, blogID)
profiles[shopID].Name    // "Shop"
profiles[shopID].IconURL // …/128.png, empty without an icon; /64.png and /256.png are there too
```

An ID that ward does not know is missing from the answer. ward limits how often one address may ask: keep an answer for a minute or longer, with a deadline in `ctx`, and go on with the ID while ward cannot be reached.

## Machines

A [machine](https://github.com/luminyra/ward#machines) is a principal that is not a person, such as an AI agent. Its ID, the `sub` of its tokens, is `machine_` and a UUID, so `Identity.IsMachine()` tells it from a user even behind a gateway, whose headers carry nothing else; with a token, `MachineKind` and `OwnerID` say more. It has no `SessionID`, and its `DeviceID` is the key it signed in with. On the machine:

```go
key, _, err := ward.GenerateMachineKey()                           // once
enrolled, err := ward.EnrollMachine(ctx, nil, issuer, code, key, host) // once, with the backend's code
tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: issuer, MachineID: enrolled.MachineID, Key: key})
token, err := tokens.Token(ctx) // renewed at four fifths of its lifetime without holding callers up; a seal.TokenSource
```

`*TokenError` carries the token endpoint's OAuth error, such as `invalid_client` for a disabled machine or a removed key. `Issuer` must be ward's `issuer` setting, as ward takes only what was signed for it. Where the machine reaches ward at another address, set `TokenURL` to the token endpoint there.

## Serving many apps

One verifier takes the tokens of every app it lists; `Identity.AppID` says whose a request is.

**Apps that come and go.** Where operators choose the apps while the service runs, `apps.Verifier` asks for the list at each call. It fetches ward's keys once for all of them, so that turning an app on needs no answer of ward's. A token of an app that is served no longer is refused with an error that matches `apps.ErrNotServed`, so a service that forgets to look the app up lets nobody in, and `Logger` gets a line at info with the app:

```go
verifier := &apps.Verifier{Apps: settings.On, Config: ward.VerifierConfig{Issuer: issuer}, Logger: logger}
ctx, err := verifier.Authenticate(ctx, authorization)            // or ReadIdentity
if errors.Is(err, apps.ErrNotServed) { … }                       // also when none is served, apps.ErrNoApps
```

**Apps that ward deleted.** ward keeps its events for 7 days, so a service that was down for longer never hears that an app is gone. Run an `apps.Sweep` every hour, on each replica, beside `apps.Directory.WhenDeleted` and with the same function to remove an app: it asks ward which of the service's apps it still has, and removes one that is missing at 24 checks in a row. While ward does not answer, or refuses to, nothing is missing; when most apps are, or the `Witness`, such as the console's app, it removes nothing and fails with `apps.ErrMostGone`. `apps.SealWardKey` and `OpenWardKey` seal the key of each app at ward for the service's database, and `apps.Webhook` takes new secrets while it serves.

**Behind a gateway.** A gateway that verified the token passes the identity on in `Identity-*` headers signed with an HMAC secret (`pass.Signer`; `Identity.Pass()` gives what to sign). Give the services the same secret, base64 (standard or URL-safe, padded or not) of at least 32 bytes such as `openssl rand -base64 32` makes, and they take a signed request as the gateway says, without the token, and still accept bearer tokens. The decoded bytes are the HMAC key, so the string is the one that [quay](https://github.com/luminyra/quay)'s and [pier](https://github.com/luminyra/pier)'s `auth.identity.secret` take; a gateway of your own signs with `pass.NewSigner` and the decoded bytes:

```go
verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: issuer, Apps: apps, GatewaySecrets: []string{secret}})
handler := verifier.HTTP(api)                                       // HTTP requests
who, err := verifier.ReadIdentity(pass.MapCarrier(msg.Headers))      // a dove message from the gateway
mw.Authenticate(verifier.Authenticate)                              // gRPC: the headers in the call's metadata, else the Bearer token
```

An HTTP-to-gRPC gateway in front of a gRPC service forwards `ward.GatewayHeaders` into the call's metadata; `ward.MetadataCarrier(md)` reads or writes them there as a `pass.Carrier`. A repeated header fails.

The identity must name a user of one of `Apps`. List the old and the new secret while rotating.

**Secret keys.** `Dial` takes each app's `sk_` key, or, for a service that only looks users up, its `rk_` key, [which only reads](https://github.com/luminyra/ward#calling-ward-from-a-backend), and `Client.App(appID)` returns the gRPC clients of that app, which send its key unless the context carries a user's token from `AsUser`. An app without a key is an error matching `ErrUnknownApp`.

```go
client, err := ward.Dial(ward.ClientConfig{
	Address:    "ward.internal:9090",
	SecretKeys: map[string]string{shopID: shopKey, blogID: blogKey},
})
targets, err := client.PushTargets(ctx, appID, userID)              // nil for a user ward no longer has
err = client.UnregisterPushToken(ctx, appID, "apns", token)          // the provider said the token is gone
shop, _ := client.App(shopID)
user, err := shop.Users.GetUser(ward.ForEndUser(ctx, ip, userAgent), &userv1.GetUserRequest{UserId: userID})
user, err = shop.Users.UpdateUser(ctx, &userv1.UpdateUserRequest{UserId: userID, Picture: new("u1/ada.webp")}) // the name stays
```

For an invitation-only app, pass the invitation in `userv1.RegisterRequest.InviteCode` to `shop.Users.Register`. When a one-time code can create an account, pass the invitation in `sessionv1.SignInWithCodeRequest.InviteCode` to `shop.Sessions.SignInWithCode`. The separate `Code` field holds the six digits Ward sent. Both invitation fields require `github.com/luminyra/ward/api` v0.11.0 or newer.

`User.Picture` is an `https://` URL or a key of the app's own; an `Identity`, read from an access token, has neither the name nor the picture.

`PushTarget` holds the session, provider, token, APNs environment, the session's device and when the token was set.

**Discovery, tracing and breakers.** `Connect` takes the options of [trans/rpc](https://github.com/luminyra/trans) instead of gRPC dial options. With a discoverer such as the one [disc/consul](https://github.com/luminyra/disc) `Join` returns, `Address` may be `disc:///ward`, balanced round robin over the instances that pass their checks. [obs/oteltrans](https://github.com/luminyra/obs) `Client` adds a client span that carries the trace to ward, a default deadline, retries of idempotent methods and a breaker:

```go
opts := oteltrans.Client(ins, oteltrans.ClientConfig{Name: "ward", Discoverer: discoverer, Metrics: otelresil.New(ins)})
client, err := ward.Connect(ward.ClientConfig{Address: "disc:///ward", SecretKeys: keys}, opts)
```

**Webhooks.** ward signs each webhook with the secrets of the subscription it belongs to. A subscription that takes the events of every app has one secret, which goes in `Secrets`; an app's own subscription has its own, which go in `AppSecrets` under the app's ID. A request is checked with `Secrets` and the secrets of the app its body names, so the secret of one app never passes an event of another. `app.deleted` passes with `Secrets` alone, as ward does not send it to an app's own webhooks.

```go
handler, err := ward.Webhook{
	Events: ward.Events{
		User:              usersChanged,
		SessionEnded:      kickSession,
		PushTokensChanged: dropCachedTargets,
	},
	Secrets:    []string{allAppsSecret},
	AppSecrets: map[string][]string{shopID: {shopSecret, shopOldSecret}},
}.Handler()
http.Handle("POST /hooks/ward", handler)
```

It answers 204 to what it handled and to types it does not know, 401 to a request ward did not sign, or whose body names no app when there are only `AppSecrets`, 413 to a body over 1 MiB, 405 to anything but POST and 500 when a function fails, which ward retries.

**NATS.** With `nats` configured, ward also publishes every event to JetStream, on the subject `<prefix>.<app ID>.<type>`, such as `ward.events.<app ID>.session.ended`, in the stream `WARD_EVENTS`. The payload is the webhook body, the dove message ID is the event's ID, the key is the ID of the user, machine or app it is about, and the headers `Ward-Event-Type` and `Ward-App-Id` say the type and the app. Subscribe with dove/nats and give the deliveries to the same `Events`:

```go
events := ward.Events{AppID: appID, User: userChanged}
consumer, err := nats.NewGrantConsumer(conn, nats.Grant{Stream: "WARD_EVENTS", Consumer: "shop"}, events.Dove(), dove.ConsumerConfig{})
err = consumer.Start(ctx) // or run it with srv
```

That is the backend of an app: whoever runs NATS made a consumer of its own events for it, `shop`, and an account that may read it and nothing else, as [dove](https://github.com/luminyra/dove#let-an-app-read-its-own-events-alone) describes. `AppID` has the SDK drop, and log, an event of any other app. An empty `AppID` takes the events of every app and says nothing about it: over a webhook or a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.

A service of the platform makes its consumer itself:

```go
consumer, err := nats.NewConsumer(nats.Config{JS: js, Stream: "WARD_EVENTS"},
	nats.Subscription{Topic: event.Filter("", "", "user.>"), Group: "lark"}, events.Dove(), dove.ConsumerConfig{})
```

`Events.Dove()` is the bare `dove.Handler`, for a consumer of your own. A body that is not an event, or whose data does not match its type, is marked `dove.Permanent`; a function's error has it delivered again. Subscribe to `event.Filter("", "", "session.>")`, `ward.events.*.session.>`, for some types alone.

## Events

`Events` holds a function per kind: `User` for `user.created`, `user.updated` and `user.deleted`, `SessionEnded`, `PushTokensChanged`, `Machine` for the machine events, `ReportCreated` and `ReportSettled` for the reports of users, and `App` for `app.deleted`, after which nobody of the app gets an event of their own: delete what is kept of all of it, best through `apps.Directory.WhenDeleted`, which first asks ward whether the app is gone. It comes over NATS and from a webhook of ward's configuration, not from the app's own, which went with it. A nil function drops its events, and so are types ward adds later. A function that returns an error has the event sent again. Delivery is at least once on both ways, and an event sent both ways has the same ID on each (`Message.ID`, the `Webhook-Id` or the dove message ID): drop one already handled.

## Sessions that have ended

An access token is checked without asking ward, so that it goes on working after its session ended, its user was disabled or its app was deleted, until it expires: up to `tokens.access_ttl`, 15 minutes. `Ended` has a service refuse it at once. It remembers what ward's events tell, for as long as such a token may last:

```go
ended := &ward.Ended{} // TTL: 16 minutes, for ward's default access_ttl
verifier := &apps.Verifier{Apps: served, Config: cfg, Ended: ended} // or ended.Check(id) after ward.Verifier
```

Give each process a consumer of its own for `ended.Events()`, not one that replicas share, and have it start at `ended.Since()`, so that what ended before the start counts too. In the moment between, and while the service does not hear ward, a token goes on until it expires.

## Users deleted unheard

The event of a deletion is lost to a service that did not listen yet, or was down for longer than ward's stream keeps events. [`leavers`](leavers) gives such a service a command that all of Luminyra's word alike, `SERVICE user delete APP [ID...] [-yes] [flags]`:

```go
app, ids, yes, flags, err := leavers.Args(args) // what comes after "user delete"
…
err = leavers.Sweep{
	Ward: "https://auth.example.com", App: app, Key: secretKey, // and Client, for mutual TLS
	IDs: ids, Yes: yes, Out: os.Stdout,
	Known:    store.UsersOf,      // every user and machine of the app but those already handled
	Describe: store.WhatIsKeptOf, // "3 orders, 1 subscription", or leavers.ErrUnknown
	Delete:   store.Forget,       // what the event would have done
}.Run(ctx)
```

Ward keeps no list of whom it deleted, so the sweep asks it about everyone the service has, or about the IDs that the operator named, by the same rules:

- Without `-yes` it only says who would go and what they would lose. With it, it looks from the start again, and deletes.
- The key must be of the app, which ward confirms at `/oauth2/revoke`: to the key of another app, everybody would be deleted.
- Only a UUID in lower case with hyphens, or `machine_` and one, is asked about.
- Deleted is only whom ward answers 404 about with the domain `ward.luminyra.dev` and the reason `USER_NOT_FOUND`, or `MACHINE_NOT_FOUND` of a machine. A disabled user is still there. Any other answer, a redirect included, leaves the ID unsettled and untouched. Ward is asked again when it answers 429 or 503.
- Ward must know somebody of the app. When it knows none of the named IDs, the sweep goes on through the others that the service has until it finds one.
- Nobody whom ward does not have may be newer than everyone whom it has: ward's IDs tell when they were made, and the last to register are missing when ward was restored from a backup, or is a test ward with a copy of production. The sweep then lists, stops with `leavers.ErrOldWard`, and deletes them only when their IDs are named, as when it was only the newest user who left.
- Everything is asked before anything is deleted, and it stops at 20 unsettled answers. Each ID is asked about once more right before it is deleted.
- An ID that the service has no record of is skipped, and nothing is noted down for it.

**After ward was restored from a backup, do not use `-yes`** before you compared the lines, which say when each ID was made: whoever registered between the backup and the restore is unknown to ward, and not deleted. As soon as somebody registers at the restored ward, the check above no longer notices. Nor use it with an address that is not production's ward. When every user of an app was deleted, ward knows nobody and the sweep stops, also for named IDs: have the service handle those by other means.

Each ID to delete has a line, and the last line is the sum. An error that matches `leavers.ErrIncomplete` means that somebody was left unsettled or that it stopped, for which a command ends with 1; `leavers.ErrUsage` is a mistake in the arguments, for which it ends with 2. The flags that `Args` returns are for the service's own parser, which must refuse arguments that belong to no flag.

## Operator API (`sdk/admin`)

Use `Apps` for application settings, credentials, sign-up policy and webhooks, and `Users` for cross-app user administration (`ward.admin`). A deployment's `admin_token` or an administrator's Ward access token is required. For one application's backend operations, keep using `ward.Client.App` with an `sk_` or `rk_` key. The operator client drops `x-ward-for-app` and `x-ward-app` to prevent implicit changes of scope.

Import the [admin subpackage](admin) in a trusted Go backend from a revision
that includes it. Keep credentials off the frontend. Dial once, share the
connection across requests and call `Close` at shutdown. Use `Connect` with
`rpc.ClientOptions` for service discovery (`disc:///ward`), custom TLS or
interceptors. TLS is on by default.

```go
import (
    "context"
    appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
    "github.com/luminyra/ward/sdk/go/admin"
)

func listApps(ctx context.Context, c *admin.Client, token string) (*appv1.ListAppsResponse, error) {
    return c.Apps.ListApps(admin.AsOperator(ctx, token), &appv1.ListAppsRequest{})
}
```

Create `c` with `admin.Dial(admin.ClientConfig{Address: "ward.example.org:9090"})`
and check the error. Pass a context with a deadline and the raw token without
`Bearer `. Calls replace outgoing authorization and remove delegated identities.
A missing or malformed credential returns `admin.ErrOperatorToken` locally.
The server authenticates the operator and enforces permissions.
