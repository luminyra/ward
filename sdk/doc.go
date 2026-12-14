// Package ward is what an app's backend needs to use ward:
//
//   - NewVerifier checks the access tokens of requests with ward's public
//     keys, without calling ward, and FromContext says who is calling.
//   - RequireRole and Authorize let through who has the roles.
//   - Webhook receives what ward posts: changes to users, ends of sessions
//     and changes of their push tokens.
//   - Dial calls ward's API with the app's secret key.
//
// Signing users in needs none of it: ward is an OpenID Provider, which any
// OpenID Connect library signs in with.
//
// The package is named ward and its path ends in sdk, so import it by name:
//
//	import ward "github.com/luminyra/ward/sdk"
package ward
