// Package session models signed-in sessions. A session lives as long as
// its user keeps refreshing it, up to a fixed lifetime, and holds one valid
// refresh token at a time.
package session
