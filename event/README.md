# ward/event

What [ward](https://github.com/luminyra/ward) tells apps' backends of: the types and bodies of its events, which it posts to webhooks and publishes to NATS.

```sh
go get github.com/luminyra/ward/event
```

The module imports nothing but the standard library, so any service can decode ward's events without ward's gRPC contract. A Go backend usually receives them through [`sdk`](../sdk).

| Type | Data |
|---|---|
| `user.created`, `user.updated`, `user.deleted` | `UserData`: `appId` and the `user` as it is after the change |
| `session.ended` | `SessionData`: `appId`, `userId`, `sessionId`, `reason`, `endTime`, `device` |
| `session.push_tokens_changed` | `PushTokensData`: `appId`, `userId`, `sessionId`, `providers` |

`Message[D]` is the body: `type`, `timestamp` and `data`. Its `ID` is not in the body: it is the `Webhook-Id` header of a webhook and the dove message ID (`Dove-Id`) of a NATS message, the same for one event either way. ward may add types; acknowledge and ignore those you do not know.

**NATS.** ward publishes each event on `Subject(prefix, type)`, `<prefix>.<type>`, with `DefaultSubjectPrefix` `ward.events`, such as `ward.events.session.ended`; subscribe to `ward.events.>` for all of them. The headers `HeaderType` (`Ward-Event-Type`) and `HeaderApp` (`Ward-App-Id`) carry the type and the app.

**Patterns.** A webhook subscription takes the types its patterns name: a type, a prefix ending in `*` such as `session.*`, or `*`. `Type.Matches(pattern)` and `Type.MatchesAny(patterns)` decide as ward does; no pattern takes every type. `Types` lists the types ward sends.
