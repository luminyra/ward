package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"sync/atomic"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/glot"
	"github.com/luminyra/seal"
	"github.com/luminyra/sl"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// A request carries one of four credentials:
//
//   - Authorization: Bearer sk_... from an app's backend, which acts for
//     that app.
//   - Authorization: Bearer <admin_token> from the operator, who
//     manages apps and their users.
//   - Authorization: Bearer <access token> from a signed-in user, who
//     manages their own account.
//   - X-Ward-App: <app ID> from a browser, which names an app but proves
//     nothing. Only public methods accept it.

// AppHeader names the calling app by its ID. The HTTP gateway
// forwards the X-Ward-App header under the same name.
const AppHeader = "x-ward-app"

// ClientIPHeader carries the end user's address on calls from an app's
// backend, which ward would otherwise see as the client. Ward trusts it
// only with a secret key.
const ClientIPHeader = "x-ward-client-ip"

// ClientUserAgentHeader carries the end user's User-Agent on calls from an
// app's backend, like ClientIPHeader.
const ClientUserAgentHeader = "x-ward-client-user-agent"

// UserAgentHeader carries the User-Agent of an HTTP request. The gateway
// sets it, replacing whatever the client sent.
const UserAgentHeader = "x-ward-user-agent"

// The scopes of methods that are not public, each naming who may call.
const (
	// ScopeAdmin is required by the operator's management methods.
	ScopeAdmin = "ward.admin"
	// ScopeBackend is required by methods for an app's backend.
	ScopeBackend = "ward.backend"
	// ScopeUser is required by a signed-in user's methods.
	ScopeUser = "ward.user"
)

// scopeCallers is who holds each scope.
var scopeCallers = map[string]callerKind{ScopeAdmin: operator, ScopeBackend: backend, ScopeUser: signedIn}

// secretKeyPrefix tells an app's key from the admin token.
const secretKeyPrefix = "sk_"

type callerKind int

const (
	// anonymous is the zero callerKind: a request without credentials.
	anonymous callerKind = iota
	browser
	backend
	operator
	signedIn
)

// caller is who sent a request. The zero caller is anonymous.
type caller struct {
	kind callerKind
	// AppID is the app of a browser, a backend or a signed-in user, who
	// alone has a UserID and a SessionID.
	session.Identity
}

// callerOf returns the caller identify found, or the anonymous caller.
func callerOf(ctx context.Context) caller {
	c, _ := ctx.Value(callerKey{}).(caller)
	return c
}

type (
	callerKey   struct{}
	clientIPKey struct{}
)

// Directory looks up the app that a request names.
type Directory interface {
	// App fails with app.ErrNotFound for an unknown app.
	App(ctx context.Context, id uuid.UUID) (*app.App, error)
	// CachedSecretKey never loads missing keys.
	CachedSecretKey(secret string) (*app.App, bool)
	// BySecretKey fails with app.ErrNotFound for a key no app has.
	BySecretKey(ctx context.Context, secret string) (*app.App, error)
}

// Authenticator identifies the user of an access token.
type Authenticator interface {
	// Authenticate fails with session.ErrInvalidAccessToken for a token
	// that no longer, or never did, speak for a user.
	Authenticate(ctx context.Context, accessToken string, check func(uuid.UUID) error) (session.Identity, error)
}

// Auth identifies callers and enforces method scopes.
type Auth struct {
	apps  Directory
	users Authenticator
	admin atomic.Pointer[adminToken]
}

// adminToken is the hash of the operator's token; enabled is false when no
// admin token is configured.
type adminToken struct {
	hash    [sha256.Size]byte
	enabled bool
}

// NewAuth checks app credentials in apps and access tokens with users. An
// empty adminToken disables the operator credential.
func NewAuth(apps Directory, users Authenticator, adminToken string) *Auth {
	a := &Auth{apps: apps, users: users}
	a.SetAdminToken(adminToken)
	return a
}

// SetAdminToken replaces the operator's token, for calls that start from
// now on; empty disables the operator credential.
func (a *Auth) SetAdminToken(token string) {
	a.admin.Store(&adminToken{hash: sha256.Sum256([]byte(token)), enabled: token != ""})
}

// Middleware returns ward's RPC middleware in the order the server must
// run it: identify the caller, on public methods too, which need the
// caller's app and address; log the call, with the caller known; check
// access; limit the client; note the language of the call; and turn domain errors into ward's public ones,
// so the servers return them as they are.
func Middleware(auth *Auth, clients Limiter, logger *slog.Logger, logs mw.LogConfig, messages *glot.Bundle) []mw.Server {
	return []mw.Server{
		mw.Identify(func(ctx context.Context, authorization string) (context.Context, error) {
			return auth.identify(ctx, authorization, clients)
		}),
		mw.Log(logger, logs),
		mw.Authorize(auth.authorize),
		ClientLimit(clients),
		Language(messages),
		mw.MapErrors(toPublic),
	}
}

// identify stores the caller in the context. A request without credentials
// passes through anonymous; a bad credential fails even on a public method.
func (a *Auth) identify(ctx context.Context, authorization string, clients Limiter) (context.Context, error) {
	c, err := a.caller(ctx, authorization, clients)
	if err != nil {
		return nil, err
	}
	if c.kind != anonymous {
		ctx = context.WithValue(ctx, callerKey{}, c)
		// A call through the HTTP gateway names its app in the access log
		// too, which is written outside the call.
		sl.AddRequestAttrs(ctx, LogAttrs(ctx)...)
	}
	var address string
	if ip := clientIP(ctx, c); ip.IsValid() {
		ctx = context.WithValue(ctx, clientIPKey{}, ip)
		address = ip.String()
	}
	ctx = activity.WithClient(ctx, activity.NewClient(address, userAgent(ctx, c)))
	return ctx, nil
}

// caller finds who sent the request. Each refusal says why, for the HTTP
// gateway's debug log, while the client sees one public error.
func (a *Auth) caller(ctx context.Context, authorization string, clients Limiter) (caller, error) {
	if authorization != "" {
		scheme, token, ok := strings.Cut(authorization, " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || token == "" {
			if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
				return caller{}, err
			}
			return caller{}, errs.Wrap(errCredentials, "malformed authorization header")
		}
		if strings.HasPrefix(token, secretKeyPrefix) {
			if cached, ok := a.apps.CachedSecretKey(token); ok {
				return caller{kind: backend, AppID: cached.ID()}, nil
			}
			if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
				return caller{}, err
			}
			found, err := a.apps.BySecretKey(ctx, token)
			if errors.Is(err, app.ErrNotFound) {
				return caller{}, errs.Wrap(errCredentials, "unknown secret key")
			}
			if err != nil {
				return caller{}, err
			}
			return caller{kind: backend, AppID: found.ID()}, nil
		}
		given := sha256.Sum256([]byte(token))
		if admin := a.admin.Load(); admin.enabled && subtle.ConstantTimeCompare(given[:], admin.hash[:]) == 1 {
			return caller{kind: operator}, nil
		}
		if !isJWT(token) {
			if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
				return caller{}, err
			}
			return caller{}, errs.Wrap(errCredentials, "wrong or disabled admin token")
		}
		return a.user(ctx, token, clients)
	}
	values := metadata.ValueFromIncomingContext(ctx, AppHeader)
	if len(values) == 0 {
		return caller{}, nil
	}
	if len(values) > 1 {
		return caller{}, errs.Wrap(errUnknownApp, "several app headers")
	}
	id, err := app.ParseID(values[0])
	if err != nil {
		return caller{}, errs.Wrap(errUnknownApp, "malformed app ID")
	}
	if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
		return caller{}, err
	}
	found, err := a.apps.App(ctx, id)
	if errors.Is(err, app.ErrNotFound) {
		return caller{}, errs.Wrap(errUnknownApp, "no such app")
	}
	if err != nil {
		return caller{}, err
	}
	return caller{kind: browser, AppID: found.ID()}, nil
}

// user identifies the signed-in user of an access token. An app named in
// the request must be the token's.
func (a *Auth) user(ctx context.Context, token string, clients Limiter) (caller, error) {
	who, err := a.users.Authenticate(ctx, token, AccessCheck(clients, clientIP(ctx, caller{})))
	if errors.Is(err, session.ErrInvalidAccessToken) {
		return caller{}, errs.Wrap(errAccessToken, "rejected access token")
	}
	if err != nil {
		return caller{}, err
	}
	for _, named := range metadata.ValueFromIncomingContext(ctx, AppHeader) {
		if id, err := app.ParseID(named); err != nil || id != who.AppID {
			return caller{}, errs.Wrap(errAccessToken, "access token of another app")
		}
	}
	return caller{kind: signedIn, Identity: who}, nil
}

// IsAccessToken reports whether an Authorization header carries something
// shaped like a user's access token, as opposed to a secret key or the
// admin token. It does not verify it.
func IsAccessToken(authorization string) bool {
	scheme, token, ok := strings.Cut(authorization, " ")
	return ok && strings.EqualFold(scheme, "bearer") && !strings.HasPrefix(token, secretKeyPrefix) && isJWT(token)
}

// isJWT reports whether token has the three parts of a JWT.
func isJWT(token string) bool { return strings.Count(token, ".") == 2 }

// clientIP finds the end user's address: the one a backend reports, or
// else the address the request came from, which for a call through the
// gateway is the browser's, behind any trusted proxies. A backend that
// reports none has no client address, since its own would stand for all
// its users. Any zone is dropped: it names a network interface of the
// sender, not the user, and a reported one is as long as the header.
func clientIP(ctx context.Context, c caller) netip.Addr {
	if c.kind == backend {
		return singleIP(ctx, ClientIPHeader)
	}
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return netip.Addr{}
	}
	addr, err := netip.ParseAddrPort(p.Addr.String())
	if err != nil {
		return netip.Addr{}
	}
	return addr.Addr().Unmap().WithZone("")
}

func singleIP(ctx context.Context, key string) netip.Addr {
	values := metadata.ValueFromIncomingContext(ctx, key)
	if len(values) != 1 {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(values[0]))
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap().WithZone("")
}

// userAgent finds what the end user's client calls itself: what a backend
// reports, or else the User-Agent of the request, over HTTP or gRPC.
func userAgent(ctx context.Context, c caller) string {
	keys := []string{UserAgentHeader, "user-agent"}
	if c.kind == backend {
		keys = []string{ClientUserAgentHeader}
	}
	for _, key := range keys {
		if values := metadata.ValueFromIncomingContext(ctx, key); len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

// ClientIP returns the end user's address, or the zero Addr when it is
// unknown.
func ClientIP(ctx context.Context) netip.Addr {
	ip, _ := ctx.Value(clientIPKey{}).(netip.Addr)
	return ip
}

// authorize admits each method's scope to the caller who holds it. A method
// with no scope that is not public admits backends and the operator. A
// browser proves nothing, so it counts as anonymous.
func (a *Auth) authorize(ctx context.Context, scopes ...string) error {
	c := callerOf(ctx)
	if c.kind == anonymous || c.kind == browser {
		return errCredentials
	}
	// mw.Authorize answers PermissionDenied for seal.ErrForbidden.
	if len(scopes) == 0 && c.kind == signedIn {
		return seal.ErrForbidden
	}
	for _, s := range scopes {
		if holder, ok := scopeCallers[s]; !ok || c.kind != holder {
			return seal.ErrForbidden
		}
	}
	return nil
}

// LogAttrs returns the calling app's ID as app.id, and a signed-in user's as
// user.id, for log records. It returns nil for the operator and anonymous
// callers.
func LogAttrs(ctx context.Context) []slog.Attr {
	c := callerOf(ctx)
	switch c.kind {
	case browser, backend:
		return []slog.Attr{slog.String("app.id", c.AppID.String())}
	case signedIn:
		return []slog.Attr{slog.String("app.id", c.AppID.String()), slog.String("user.id", c.UserID.String())}
	}
	return nil
}

// CallerApp returns the app a browser named, a backend key belongs to or a
// user signed in to. It fails for anonymous and operator callers.
func CallerApp(ctx context.Context) (uuid.UUID, error) {
	if c := callerOf(ctx); c.kind == browser || c.kind == backend || c.kind == signedIn {
		return c.AppID, nil
	}
	return uuid.UUID{}, errs.Wrap(errUnknownApp, "the caller names no app")
}

// signedInUser returns the signed-in caller, or errCredentials.
func signedInUser(ctx context.Context) (session.Identity, error) {
	c := callerOf(ctx)
	if c.kind != signedIn {
		return session.Identity{}, errs.Wrap(errCredentials, "the caller is not signed in")
	}
	return c.Identity, nil
}
