package rpc

import (
	"context"
	"encoding/hex"
	"errors"
	"net/netip"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans/rpc/mw"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
)

// Limiter allows a bounded number of actions per key.
type Limiter interface {
	Allow(key string) bool
}

// ClientLimit limits each end user's address across every method except the
// operator's. An IPv6 address counts by its /64 prefix, which is usually
// what one subscriber or host holds. A signed-in user's calls
// count against the user instead, wherever they come from, so that
// a backend forwarding many users' calls does not share one budget among
// them. It runs after Auth's middleware, which finds the caller and the
// client address. A nil Limiter allows everything.
//
// A device that waits for its approval elsewhere asks every few seconds how the
// sign-in stands. Those calls count against waiting instead, so that the open
// sign-in pages of one office do not keep it from signing in.
func ClientLimit(l, waiting Limiter) mw.Server {
	return mw.Server{Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		l := l
		if info.FullMethod == sessionv1.SessionService_GetDeviceLogin_FullMethodName {
			l = waiting
		}
		if key := clientKey(ctx); key != "" && !allow(l, key) {
			return nil, errs.Wrap(errRateLimited, "client over its limit")
		}
		return next(ctx, req)
	}}
}

// clientKey names who a call counts against, or "" for no one.
func clientKey(ctx context.Context) string {
	switch c := callerOf(ctx); {
	case c.kind == operator || c.admin:
		return ""
	case c.kind == signedIn:
		return "user/" + c.UserID.String()
	}
	if ip := ClientIP(ctx); ip.IsValid() {
		return ipKey(ip)
	}
	return ""
}

// AccessCheck charges each verified subject before any session lookup.
// Invalid credentials use the peer address, never an unverified claim.
func AccessCheck(l Limiter, ip netip.Addr) func(uuid.UUID) error {
	return func(id uuid.UUID) error {
		if id == (uuid.UUID{}) {
			return CheckLookup(l, ip)
		}
		if !allow(l, "lookup/user/"+id.String()) {
			return errRateLimited
		}
		return nil
	}
}

// ServiceAccessCheck charges each verified subject whose token a platform
// service presents, apart from the subject's own lookups. An invalid
// credential costs nothing: it is refused before any session is read, and
// counting it by service would let one caller use up the others' budget.
func ServiceAccessCheck(l Limiter, service string) func(uuid.UUID) error {
	return func(id uuid.UUID) error {
		if id != (uuid.UUID{}) && !allow(l, "lookup/service/"+service+"/"+id.String()) {
			return errRateLimited
		}
		return nil
	}
}

// IsRateLimited reports whether a lookup budget was exhausted.
func IsRateLimited(err error) bool { return errors.Is(err, errRateLimited) }

// CheckLookup bounds authentication work before a credential has been
// verified. Never use an unverified backend's forwarded address here.
func CheckLookup(l Limiter, ip netip.Addr) error {
	if ip.IsValid() && !allow(l, "lookup/"+ipKey(ip)) {
		return errRateLimited
	}
	return nil
}

// CheckOrigin counts browser checks separately so one request with Origin
// can still use its full authentication budget.
func CheckOrigin(l Limiter, address string) error {
	if at, err := netip.ParseAddrPort(address); err == nil && !allow(l, "origin/"+ipKey(at.Addr().Unmap().WithZone(""))) {
		return errRateLimited
	}
	return nil
}

// Counter allows a bounded number of actions per key, counted across every
// instance of ward.
type Counter interface {
	// Allow counts an action by the rate, the zero one being the
	// configuration's.
	Allow(ctx context.Context, key string, rate app.Rate) (bool, error)
}

// AccountLimit limits the calls that act on one account in two buckets.
// PerSource counts the calls from one client address, keyed by the account
// and the address, so that one source trying again and again is stopped
// soon; PerAccount counts the calls from every address, so that many
// sources together are stopped too. A call PerSource refuses takes nothing
// from PerAccount: a source attacking an account spends little of the
// account's budget, and the owner signing in from elsewhere is not locked
// out unless many sources join in. A call without a client address counts
// against PerAccount alone. A nil Counter allows everything.
//
// The use cases ask it once a request is known to reach an account, so that
// one they would refuse anyway costs the account nothing.
type AccountLimit struct {
	PerSource  Counter
	PerAccount Counter
	// PerAddress, when set, counts the calls from one client address across
	// every account, for what is worth trying on many.
	PerAddress Counter
	// Rates, when set, are those of the app's pool for PerSource and
	// PerAccount.
	Rates func(app.AccountRates) app.RatePair
}

// Allow counts a call on the account of the app's pool with the identifier,
// from the client address of ctx. Identifiers differing only by case are one
// account.
func (l AccountLimit) Allow(ctx context.Context, a *app.App, id user.Identifier) error {
	var rates app.RatePair
	if l.Rates != nil {
		rates = l.Rates(a.AccountRates())
	}
	return l.count(ctx, a.PoolID().String()+"/"+id.Key(), rates)
}

// count counts a call on the account, from the client address of ctx.
func (l AccountLimit) count(ctx context.Context, account string, rates app.RatePair) error {
	if ip := ClientIP(ctx); ip.IsValid() {
		if err := take(ctx, l.PerSource, account+"|"+ipKey(ip), rates.PerSource); err != nil {
			return err
		}
		if err := take(ctx, l.PerAddress, ipKey(ip), app.Rate{}); err != nil {
			return err
		}
	}
	return take(ctx, l.PerAccount, account, rates.PerAccount)
}

// FactorLimit limits the entries of second factors as AccountLimit limits
// calls, counting each of an account's passwords apart.
type FactorLimit AccountLimit

// Allow counts an entry for the user's account while it has the password.
func (f FactorLimit) Allow(ctx context.Context, userID uuid.UUID, password factor.Digest) error {
	return AccountLimit(f).count(ctx, userID.String()+"/"+hex.EncodeToString(password[:]), app.RatePair{})
}

// TextLimit limits the text messages, which cost money, by who causes them:
// PerSource counts those of one client address and, apart from it, those of
// one signed-in user, and PerApp those of one app, to whatever numbers. What
// PerSource refuses takes nothing from PerApp.
type TextLimit struct {
	PerSource Counter
	PerApp    Counter
}

// Allow counts a text of the app, asked from the client address of ctx by the
// user, who is zero for someone not signed in.
func (t TextLimit) Allow(ctx context.Context, a *app.App, userID uuid.UUID) error {
	if ip := ClientIP(ctx); ip.IsValid() {
		if err := take(ctx, t.PerSource, ipKey(ip), app.Rate{}); err != nil {
			return err
		}
	}
	if userID != (uuid.UUID{}) {
		if err := take(ctx, t.PerSource, "user/"+userID.String(), app.Rate{}); err != nil {
			return err
		}
	}
	return take(ctx, t.PerApp, a.ID().String(), a.TextRate())
}

// DeviceLoginLimit limits the sign-ins that one client address begins and that
// wait for another device.
type DeviceLoginLimit struct {
	PerAddress Counter
}

// AllowBegin counts a sign-in begun from the client address of ctx. A call
// without one, from a backend that reports none, counts against nothing.
func (d DeviceLoginLimit) AllowBegin(ctx context.Context) error {
	if ip := ClientIP(ctx); ip.IsValid() {
		return take(ctx, d.PerAddress, ipKey(ip), app.Rate{})
	}
	return nil
}

// RegistrationLimit limits the clients, such as MCP clients, that one client
// address registers.
type RegistrationLimit struct {
	PerAddress Counter
}

// AllowRegistration counts a registration from the client address of ctx, and
// those without one together.
func (l RegistrationLimit) AllowRegistration(ctx context.Context) error {
	key := "unknown"
	if ip := ClientIP(ctx); ip.IsValid() {
		key = ipKey(ip)
	}
	return take(ctx, l.PerAddress, key, app.Rate{})
}

// MachineLimit limits the token requests of one machine, from wherever it
// asks, once its assertion is verified.
type MachineLimit struct {
	PerMachine Counter
}

// AllowMachine counts a token request of the machine.
func (m MachineLimit) AllowMachine(ctx context.Context, machineID uuid.UUID) error {
	return take(ctx, m.PerMachine, "machine/"+machineID.String(), app.Rate{})
}

// take counts a call against the key, failing with errRateLimited when the
// key has no more.
func take(ctx context.Context, c Counter, key string, rate app.Rate) error {
	if c == nil {
		return nil
	}
	ok, err := c.Allow(ctx, key, rate)
	if err != nil {
		return err
	}
	if !ok {
		return errs.Wrap(errRateLimited, "account over its limit")
	}
	return nil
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
