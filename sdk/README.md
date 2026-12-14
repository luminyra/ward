# ward/sdk

What an app's Go backend uses [ward](https://github.com/luminyra/ward) with, without ward's server.

```sh
go get github.com/luminyra/ward/sdk
```

The package is named `ward`:

```go
import ward "github.com/luminyra/ward/sdk"
```

| To | Use |
|---|---|
| Verify the access tokens of requests | `NewVerifier`, `FromContext`, `IdentityOf` |
| Let through who has a role | `RequireRole`, `RequireOrganizationRole`, `Authorize` for trans, `Identity.HasRole` |
| Receive webhooks | `Webhook` |
| Call ward with a secret key | `Dial`, `ForEndUser`, `AsUser` |

Signing users in needs none of it: ward is an OpenID Provider. See [using ward from an app](https://github.com/luminyra/ward#using-ward-from-an-app).
