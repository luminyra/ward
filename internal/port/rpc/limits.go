package rpc

import (
	"context"
	"net/netip"
	"strings"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
)

// Limiter allows a bounded number of actions per key.
type Limiter interface {
	Allow(key string) bool
}

// accountMethods prefixes the methods of a signed-in user's own account.
const accountMethods = "/ward.account.v1."

// ClientLimit limits each end user's address across every method except the
// operator's. An IPv6 address counts by its /64 prefix, which is usually
// what one subscriber or host holds. A signed-in user's calls on their own
// account count against the user instead, wherever they come from, so that
// a backend forwarding many users' calls does not share one budget among
// them. It runs after Auth's middleware, which finds the caller and the
// client address. A nil Limiter allows everything.
func ClientLimit(l Limiter) mw.Server {
	return mw.Server{Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if key := clientKey(ctx, info.FullMethod); key != "" && !allow(l, key) {
			return nil, errs.Wrap(errRateLimited, "client over its limit")
		}
		return next(ctx, req)
	}}
}

// clientKey names who a call counts against, or "" for no one.
func clientKey(ctx context.Context, method string) string {
	switch c := callerOf(ctx); {
	case c.kind == operator:
		return ""
	case c.kind == signedIn && strings.HasPrefix(method, accountMethods):
		return "user/" + c.userID.String()
	}
	if ip := ClientIP(ctx); ip.IsValid() {
		return ipKey(ip)
	}
	return ""
}

// AccountLimit limits the calls that act on one account in two buckets.
// PerSource counts the calls from one client address, keyed by the account
// and the address, so that one source trying again and again is stopped
// soon; PerAccount counts the calls from every address, so that many
// sources together are stopped too. A call PerSource refuses takes nothing
// from PerAccount: a source attacking an account spends little of the
// account's budget, and the owner signing in from elsewhere is not locked
// out unless many sources join in. A call without a client address counts
// against PerAccount alone. A nil Limiter allows everything.
//
// The use cases ask it once a request is known to reach an account, so that
// one they would refuse anyway costs the account nothing.
type AccountLimit struct {
	PerSource  Limiter
	PerAccount Limiter
}

// Allow counts a call on the app's account with the address, from the
// client address of ctx. Addresses differing only by case are one account.
func (a AccountLimit) Allow(ctx context.Context, appID uuid.UUID, email user.Email) error {
	account := appID.String() + "/" + strings.ToLower(email.String())
	if !a.within(account, ClientIP(ctx)) {
		return errs.Wrap(errRateLimited, "account over its limit")
	}
	return nil
}

func (a AccountLimit) within(account string, ip netip.Addr) bool {
	if ip.IsValid() && !allow(a.PerSource, account+"|"+ipKey(ip)) {
		return false
	}
	return allow(a.PerAccount, account)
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

func allow(l Limiter, key string) bool { return l == nil || l.Allow(key) }
