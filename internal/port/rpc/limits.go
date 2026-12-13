package rpc

import (
	"context"
	"net/netip"
	"strings"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans/rpc/mw"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
)

// Limiter allows a bounded number of actions per key.
type Limiter interface {
	Allow(key string) bool
}

// Limits throttle the end-user methods. A nil Limiter allows everything.
type Limits struct {
	// ClientIP limits each end user's address across every method except
	// the operator's. An IPv6 address counts by its /64 prefix, which is
	// usually what one subscriber or host holds.
	ClientIP Limiter
	// Login limits sign-in attempts per account.
	Login AccountLimit
	// Mail limits mail per address: verification and reset links, and
	// notices of repeated sign-ups.
	Mail AccountLimit
}

// AccountLimit limits the calls that act on one account in two buckets.
// PerSource counts the calls from one client address, keyed by the account
// and the address, so that one source trying again and again is stopped
// soon; PerAccount counts the calls from every address, so that many
// sources together are stopped too. A call PerSource refuses takes nothing
// from PerAccount: a source attacking an account spends little of the
// account's budget, and the owner signing in from elsewhere is not locked
// out unless many sources join in. A call without a client address counts
// against PerAccount alone.
type AccountLimit struct {
	PerSource  Limiter
	PerAccount Limiter
}

// allow reports whether the call on the account, from ip if valid, is
// within both limits.
func (a AccountLimit) allow(account string, ip netip.Addr) bool {
	if ip.IsValid() && !allow(a.PerSource, account+"|"+ipKey(ip)) {
		return false
	}
	return allow(a.PerAccount, account)
}

// Middleware limits calls by client address, then the methods that act on
// an account by the address in the request. It runs after Auth's
// middleware, which finds the caller and the client address.
//
// A request whose fields fail the checks its handler makes before touching
// any account, such as a malformed address or, for Register, a password
// the policy refuses, counts against no account: the handler rejects it
// before doing any work, whatever the account, so it reveals nothing and
// costs nothing, and leaving it out keeps request-sized keys out of the
// limiter. A sign-in with a wrong password passes those checks and counts.
func (l Limits) Middleware() mw.Server {
	perAccount := map[string]AccountLimit{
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
		ip := ClientIP(ctx)
		if ip.IsValid() && !allow(l.ClientIP, ipKey(ip)) {
			return nil, errs.Wrap(errRateLimited, "client address over its limit")
		}
		// A call without an app fails in the handler, unlimited.
		if limit, ok := perAccount[info.FullMethod]; ok && c.kind != anonymous {
			if key, ok := accountKey(c, req); ok && !limit.allow(key, ip) {
				return nil, errs.Wrap(errRateLimited, "account over its limit")
			}
		}
		return next(ctx, req)
	}}
}

// ipKey names an IPv4 address by itself and an IPv6 address by its /64
// prefix, since a single subscriber can pick any address in theirs.
func ipKey(ip netip.Addr) string {
	if ip.Is6() {
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return ip.String()
}

// accountKey names an app's account by the address in req, which it reads
// as user.ParseEmail does, so that addresses differing only by case or
// spaces count as one and a key is never longer than a valid address. It
// reports false for a request its handler refuses before looking up the
// account: a malformed address, an empty sign-in password, or a sign-up
// password the policy rejects. These must stay checks the handler makes
// first, or a request skipped here could reach an account uncounted.
func accountKey(c caller, req any) (string, bool) {
	r, ok := req.(interface{ GetEmail() string })
	if !ok {
		return "", false
	}
	email, err := user.ParseEmail(r.GetEmail())
	if err != nil {
		return "", false
	}
	switch r := req.(type) {
	case *sessionv1.LoginRequest:
		if r.GetPassword() == "" {
			return "", false
		}
	case *userv1.RegisterRequest:
		if _, err := user.NewPassword(r.GetPassword(), email); err != nil {
			return "", false
		}
	}
	return c.appID.String() + "/" + strings.ToLower(email.String()), true
}

func allow(l Limiter, key string) bool { return l == nil || l.Allow(key) }
