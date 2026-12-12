package rpc

import (
	"context"
	"strings"
	"uuid"

	"github.com/luminyra/trans/rpc/mw"
	"google.golang.org/grpc"
)

// Limiter allows a bounded number of actions per key.
type Limiter interface {
	Allow(key string) bool
}

// Limits throttle the end-user methods. A nil Limiter allows everything.
type Limits struct {
	// ClientIP limits each end user's address across every method except
	// the operator's.
	ClientIP Limiter
	// Login limits sign-in attempts per account, whatever the address.
	Login Limiter
	// Mail limits mail per address: verification and reset links, and
	// notices of repeated sign-ups.
	Mail Limiter
}

// Middleware limits calls by client address. It runs after Auth's
// middleware, which finds the address.
func (l Limits) Middleware() mw.Server {
	return mw.Server{Unary: func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if c, ok := ctx.Value(callerKey{}).(caller); ok && c.kind == operator {
			return next(ctx, req)
		}
		if ip := ClientIP(ctx); ip.IsValid() && !allow(l.ClientIP, ip.String()) {
			return nil, errRateLimited
		}
		return next(ctx, req)
	}}
}

// account checks an app's limit for an email address. Addresses differ
// only by case or spaces count as one.
func account(l Limiter, appID uuid.UUID, email string) error {
	if !allow(l, appID.String()+"/"+strings.ToLower(strings.TrimSpace(email))) {
		return errRateLimited
	}
	return nil
}

func allow(l Limiter, key string) bool { return l == nil || l.Allow(key) }
