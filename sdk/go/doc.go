// Package ward is what a Go backend needs to use ward, for one app or for
// many, such as a gateway or a chat service that serves several:
//
//   - NewVerifier checks the access tokens of the users of the apps it
//     names, with ward's public keys and without calling ward, or the
//     Identity-* headers a gateway in front signed, after which FromContext
//     says who is calling.
//   - RequireRole and Authorize let through who has the roles.
//   - Events receives what ward tells of users, ended sessions and changed
//     push tokens: by webhook, through Webhook, or over NATS, through
//     NewConsumer.
//   - Dial calls ward's API with each app's secret key, push targets
//     included.
//
// Signing users in needs none of it: ward is an OpenID Provider, which any
// OpenID Connect library signs in with.
//
// The package is named ward and its path ends in sdk, so import it by name:
//
//	import ward "github.com/luminyra/ward/sdk/go"
package ward
