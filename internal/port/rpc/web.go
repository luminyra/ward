package rpc

import (
	"context"
	"net/http"
	"net/netip"
	"uuid"

	"github.com/luminyra/glot"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
)

// The helpers below let ward's own HTTP endpoints, such as its login page,
// treat a request as the RPC middleware does a call.

// WithRequest returns the context of r with the client's address and
// User-Agent, for limits and security events, and the language of the emails
// it causes. Trusted proxies have set r.RemoteAddr to the client's address
// already.
func WithRequest(r *http.Request, messages *glot.Bundle) context.Context {
	ctx := r.Context()
	var address string
	if at, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		ip := at.Addr().Unmap().WithZone("")
		ctx = context.WithValue(ctx, clientIPKey{}, ip)
		address = ip.String()
	}
	ctx = activity.WithClient(ctx, activity.NewClient(address, r.UserAgent()))
	return accounts.WithLanguage(ctx, messages.For(r.Header.Get("Accept-Language")).Language())
}

// Allowed counts a request of WithRequest's context against its client's
// limit.
func Allowed(ctx context.Context, clients Limiter) bool {
	ip := ClientIP(ctx)
	return !ip.IsValid() || allow(clients, ipKey(ip))
}

// AllowedUser counts a call on a user's own account against the user, as
// ClientLimit does, wherever it comes from.
func AllowedUser(clients Limiter, userID uuid.UUID) bool {
	return allow(clients, "user/"+userID.String())
}

// Public translates an error of the use cases into the one clients see.
func Public(err error) error { return toPublic(err) }
