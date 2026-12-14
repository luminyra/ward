// Package sdk is what an app's backend needs to use ward:
//
//   - NewVerifier checks the access tokens of requests with ward's public
//     keys, without calling ward, and FromContext says who is calling.
//   - Webhook receives the changes to users and the ends of sessions that
//     ward posts.
//   - Dial calls ward's API with the app's secret key.
//
// Signing users in needs none of it: ward is an OpenID Provider, which any
// OpenID Connect library signs in with.
package sdk
