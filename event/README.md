# ward/event

What [ward](https://github.com/luminyra/ward) tells apps' backends of: the types and bodies of its events, which it posts to webhooks and publishes to NATS.

```sh
go get github.com/luminyra/ward/event
```

The module depends on the standard library and [dove/envelope](https://github.com/luminyra/dove), which itself needs no other module, so any service can decode ward's events without ward's gRPC contract. A Go backend usually receives them through [`sdk`](../sdk/go).

| Type | Data |
|---|---|
| `user.created`, `user.updated`, `user.deleted` | `UserData`: `appId`, `userId` and the `user` as it is after the change (`userId`, `email`, `emailVerified`, `username`, `displayName`, `picture`, `disabled`), of which an empty or false field is left out. Of a deleted user it has the `userId` alone |
| `session.ended` | `SessionData`: `appId`, `userId`, `sessionId`, `reason`, `endTime`, `device` |
| `session.push_tokens_changed` | `PushTokensData`: `appId`, `userId`, `sessionId`, `providers` |
| `machine.created`, `machine.updated`, `machine.deleted` | `MachineData`: `appId`, `userId`, which is the machine's ID, and the `machine` (`machineId`, `kind`, `displayName`, `ownerUserId`, `organizationId`, `disabled`) as it is after the change; disabling or enabling one is an update |
| `app.deleted` | `AppData`: `appId` |

`Message[D]` is the body: `type`, `timestamp` and `data`. Its `ID` is not in the body: it is the `Webhook-Id` header of a webhook and the dove message ID (`Dove-Id`) of a NATS message, the same for one event either way. ward may add types; acknowledge and ignore those you do not know. `TypeOf(body)` and `Decode[D](id, body)` decode by hand; a body that is not an event fails with an error matching `ErrMalformed`, which a dove consumer should mark `dove.Permanent`.

**NATS.** ward publishes each event on `Subject(prefix, app, type)`, `<prefix>.<app>.<type>`, with `DefaultSubjectPrefix` `ward.events`, such as `ward.events.<app ID>.session.ended`. `Subjects(prefix, app)` filters one app's events, or every app's without one, and `Filter(prefix, app, types)` some types: `Filter("", "", "user.deleted")` is `ward.events.*.user.deleted`. Every app of a user's pool gets an event of its own. The headers `HeaderType` (`Ward-Event-Type`) and `HeaderApp` (`Ward-App-Id`) carry the type and the app.

**A deleted app.** `app.deleted` tells that an app is gone for good, with its sessions, its machines and its users, but for those that other apps share. None of them gets an event of their own, so delete what you keep of the whole app. The app's own webhooks went with it: the event comes over NATS, and to the webhooks of ward's configuration.

**Machines.** A machine is a principal that is not a person, such as an AI agent, a bot or an executor. Its ID, the `sub` of its access tokens, is `MachinePrefix` (`machine_`) and a UUID, where a user's is a bare UUID; `IsMachine(id)` tells them apart.

**Personal data.** An event stays in the stream for days and in the logs of whoever receives it. So the body has no phone number, which the backend that needs one asks ward for, and `user.deleted` has no more than the IDs: keep under the user's ID what you must find again when they are gone.

**Pictures.** `User.Picture` says where a user's picture is: a URL when it starts with `https://`, and otherwise a key that the app understands. The body of a user without one, or of a ward that knows none, has no `picture`.

**Patterns.** A webhook subscription takes the types its patterns name: a type, a prefix ending in `*` such as `session.*`, or `*`. `Type.Matches(pattern)` and `Type.MatchesAny(patterns)` decide as ward does; no pattern takes every type. `Types` lists the types ward sends.
