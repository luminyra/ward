package rpc

import (
	"context"
	"strings"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans/rpc/mw"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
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

// Middleware limits calls by client address, then the methods that act on
// an account by the address in the request. It runs after Auth's
// middleware, which finds the caller and the client address.
func (l Limits) Middleware() mw.Server {
	perAccount := map[string]Limiter{
		sessionv1.SessionService_Login_FullMethodName:             l.Login,
		userv1.UserService_Register_FullMethodName:                l.Mail,
		userv1.UserService_ResendVerificationEmail_FullMethodName: l.Mail,
		userv1.UserService_RequestPasswordReset_FullMethodName:    l.Mail,
	}
	return mw.Server{Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		c := callerOf(ctx)
		if c.kind == operator {
			return next(ctx, req)
		}
		if ip := ClientIP(ctx); ip.IsValid() && !allow(l.ClientIP, ip.String()) {
			return nil, errs.Wrap(errRateLimited, "client address over its limit")
		}
		// A call without an app fails in the handler, unlimited.
		if limiter, ok := perAccount[info.FullMethod]; ok && c.kind != anonymous {
			if r, ok := req.(interface{ GetEmail() string }); ok && !allow(limiter, accountKey(c, r.GetEmail())) {
				return nil, errs.Wrap(errRateLimited, "account over its limit")
			}
		}
		return next(ctx, req)
	}}
}

// accountKey names an app's account by its address. Addresses that differ
// only by case or spaces count as one.
func accountKey(c caller, email string) string {
	return c.appID.String() + "/" + strings.ToLower(strings.TrimSpace(email))
}

func allow(l Limiter, key string) bool { return l == nil || l.Allow(key) }
