package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/glot"
	"github.com/luminyra/seal"
	"github.com/luminyra/sl"
	"github.com/luminyra/trans/rpc/mw"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// A request carries one of four credentials:
//
//   - Authorization: Bearer sk_... from an app's backend, which acts for
//     that app, or Bearer rk_... from a service that only looks up the app's
//     users, which readOnlyMethods hold.
//   - Authorization: Bearer <admin_token> from the operator, who
//     manages apps and their users.
//   - Authorization: Bearer <access token> from a signed-in user, who
//     manages their own account, and is an operator too when Admins say so.
//   - X-Ward-App: <app ID> from a browser, which names an app but proves
//     nothing. Only public methods accept it.

// AppHeader names the calling app by its ID. The HTTP gateway
// forwards the X-Ward-App header under the same name.
const AppHeader = "x-ward-app"

// InviteHeader supports SDKs predating the invitation fields.
const InviteHeader = "x-invite-code"

func inviteCode(ctx context.Context, code string) string {
	if code != "" {
		return code
	}
	if values := metadata.ValueFromIncomingContext(ctx, InviteHeader); len(values) == 1 {
		return values[0]
	}
	return ""
}

// ForAppHeader names the app, by its ID, that an operator acts for, as
// though with the app's secret key, on the methods for backends. Ward
// refuses it from a signed-in user who is no operator, and ignores it from
// everyone else.
const ForAppHeader = "x-ward-for-app"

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

// readOnlyMethods are all that a key that only reads may call, of every method
// that ward serves, public ones included. A new method is not among them until
// somebody adds it, here and in TestReadOnlyKeys, which knows each method.
//
// They change nothing and tell no secret, key or session: what a full key learns
// of those, they leave out of their answers to one that only reads, as
// onlyReads tells them.
var readOnlyMethods = map[string]bool{
	userv1.UserService_GetUser_FullMethodName:                true,
	userv1.UserService_ListUserIdentities_FullMethodName:     true,
	userv1.UserService_ListPushTargets_FullMethodName:        true,
	accessv1.AccessService_ListOrganizations_FullMethodName:  true,
	accessv1.AccessService_GetOrganization_FullMethodName:    true,
	accessv1.AccessService_ListMembers_FullMethodName:        true,
	accessv1.AccessService_GetAccess_FullMethodName:          true,
	accessv1.AccessService_ListUsersWithRoles_FullMethodName: true,
	accessv1.AccessService_GetCallingKey_FullMethodName:      true,
	// By which a service finds that a machine was deleted.
	machinev1.MachineService_GetMachine_FullMethodName: true,
}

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
	// reader is a service with a key that only reads. It is no backend, so
	// that what asks for one refuses it.
	reader
)

// caller is who sent a request. The zero caller is anonymous.
type caller struct {
	kind callerKind
	// AppID is the app of a browser, a backend or a signed-in user, who
	// alone has a UserID and a SessionID. An operator has the app of
	// ForAppHeader, if any, and the user they signed in as, if they did.
	session.Identity
	// admin marks a signed-in user whom Admins name, an operator too.
	admin bool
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
	// CachedApp never loads a missing app.
	CachedApp(id uuid.UUID) (*app.App, bool)
	// App fails with app.ErrNotFound for an unknown app.
	App(ctx context.Context, id uuid.UUID) (*app.App, error)
	// CachedSecretKey never loads missing keys.
	CachedSecretKey(secret string) (*app.App, bool)
	// BySecretKey fails with app.ErrNotFound for a key no app has, and for
	// one that only reads.
	BySecretKey(ctx context.Context, secret string) (*app.App, error)
	// CachedReadOnlyKey and ByReadOnlyKey are the same for keys that only
	// read, and know no other.
	CachedReadOnlyKey(secret string) (*app.App, bool)
	ByReadOnlyKey(ctx context.Context, secret string) (*app.App, error)
}

// Authenticator identifies the user of an access token.
type Authenticator interface {
	// Authenticate fails with session.ErrInvalidAccessToken for a token
	// that no longer, or never did, speak for a user.
	Authenticate(ctx context.Context, accessToken string, check func(uuid.UUID) error) (session.Identity, error)
}

// Admins says which signed-in users are operators.
type Admins interface {
	IsAdmin(ctx context.Context, who session.Identity) (bool, error)
}

// Auth identifies callers and enforces method scopes.
type Auth struct {
	apps  Directory
	users Authenticator
	// admins is nil when only the admin token makes an operator.
	admins Admins
	admin  atomic.Pointer[adminToken]
	// operators holds the IDs of the users who were operators at their last
	// call, whose next one is not held to an end user's limit.
	operators sync.Map
}

// adminToken is the hash of the operator's token; enabled is false when no
// admin token is configured.
type adminToken struct {
	hash    [sha256.Size]byte
	enabled bool
}

// NewAuth checks app credentials in apps and access tokens with users. An
// empty adminToken disables the operator credential. The signed-in users of
// admins, unless it is nil, are operators too.
func NewAuth(apps Directory, users Authenticator, admins Admins, adminToken string) *Auth {
	a := &Auth{apps: apps, users: users, admins: admins}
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
// caller's app and address; log the call, with the caller known; hold a key
// that only reads to reading; check access; limit the client; note the language of the call; and turn domain errors into ward's public ones,
// so the servers return them as they are.
func Middleware(auth *Auth, clients, waiting Limiter, logger *slog.Logger, logs mw.LogConfig, messages *glot.Bundle) []mw.Server {
	return []mw.Server{
		mw.Identify(func(ctx context.Context, authorization string) (context.Context, error) {
			return auth.identify(ctx, authorization, clients)
		}),
		mw.Log(logger, logs),
		readOnlyKeys(),
		mw.Authorize(auth.authorize),
		ClientLimit(clients, waiting),
		Language(messages),
		mw.MapErrors(toPublic),
	}
}

// readOnlyKeys refuses a key that only reads all but readOnlyMethods. Public
// methods, such as Login, do not come by authorize, so this stands before it.
func readOnlyKeys() mw.Server {
	check := func(ctx context.Context, method string) error {
		if callerOf(ctx).kind == reader && !readOnlyMethods[method] {
			return errReadOnlyKey
		}
		return nil
	}
	return mw.Server{
		Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			if err := check(ctx, info.FullMethod); err != nil {
				return nil, err
			}
			return next(ctx, req)
		},
		Stream: func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if err := check(ss.Context(), info.FullMethod); err != nil {
				return err
			}
			return next(srv, ss)
		},
	}
}

// onlyReads reports whether the caller has a key that only reads.
func onlyReads(ctx context.Context) bool { return callerOf(ctx).kind == reader }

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
			return a.key(ctx, token, clients, backend, a.apps.CachedSecretKey, a.apps.BySecretKey)
		}
		if strings.HasPrefix(token, app.ReadOnlyKeyPrefix) {
			return a.key(ctx, token, clients, reader, a.apps.CachedReadOnlyKey, a.apps.ByReadOnlyKey)
		}
		given := sha256.Sum256([]byte(token))
		if admin := a.admin.Load(); admin.enabled && subtle.ConstantTimeCompare(given[:], admin.hash[:]) == 1 {
			return a.forApp(ctx, caller{kind: operator})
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
	found, err := a.app(ctx, values[0], clients)
	if err != nil {
		return caller{}, err
	}
	return caller{kind: browser, AppID: found.ID()}, nil
}

// key identifies the app of a secret key, whose bearer is a caller of kind.
func (a *Auth) key(ctx context.Context, token string, clients Limiter, kind callerKind, cached func(string) (*app.App, bool), load func(context.Context, string) (*app.App, error)) (caller, error) {
	if found, ok := cached(token); ok {
		return caller{kind: kind, AppID: found.ID()}, nil
	}
	if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
		return caller{}, err
	}
	found, err := load(ctx, token)
	if errors.Is(err, app.ErrNotFound) {
		return caller{}, errs.Wrap(errCredentials, "unknown secret key")
	}
	if err != nil {
		return caller{}, err
	}
	return caller{kind: kind, AppID: found.ID()}, nil
}

// user identifies the signed-in user of an access token. An app named in
// the request must be the token's.
func (a *Auth) user(ctx context.Context, token string, clients Limiter) (caller, error) {
	who, admin, err := a.signedIn(ctx, token, clients)
	if err != nil {
		return caller{}, err
	}
	for _, named := range metadata.ValueFromIncomingContext(ctx, AppHeader) {
		if id, err := app.ParseID(named); err != nil || id != who.AppID {
			return caller{}, errs.Wrap(errAccessToken, "access token of another app")
		}
	}
	if len(metadata.ValueFromIncomingContext(ctx, ForAppHeader)) == 0 {
		return caller{kind: signedIn, Identity: who, admin: admin}, nil
	}
	if !admin {
		return caller{}, errNotOperator
	}
	return a.forApp(ctx, caller{kind: operator, UserID: who.UserID, SessionID: who.SessionID})
}

// signedIn finds the user of an access token and whether they are an
// operator. Like the admin token's holder, an operator is not limited, but
// that is only known once the token has been looked up, so it counts from
// their second call on; whoever stops being one is limited again after one
// more call at most.
func (a *Auth) signedIn(ctx context.Context, token string, clients Limiter) (session.Identity, bool, error) {
	var subject uuid.UUID
	check := AccessCheck(clients, clientIP(ctx, caller{}))
	who, err := a.users.Authenticate(ctx, token, func(id uuid.UUID) error {
		subject = id
		if _, known := a.operators.Load(id); known {
			return nil
		}
		return check(id)
	})
	if err != nil {
		a.operators.Delete(subject)
		if errors.Is(err, session.ErrInvalidAccessToken) {
			err = errs.Wrap(errAccessToken, "rejected access token")
		}
		return session.Identity{}, false, err
	}
	admin, err := a.isAdmin(ctx, who)
	if err != nil || !admin {
		a.operators.Delete(who.UserID)
		return who, false, err
	}
	a.operators.Store(who.UserID, struct{}{})
	return who, true, nil
}

// isAdmin reports whether the signed-in user is an operator.
func (a *Auth) isAdmin(ctx context.Context, who session.Identity) (bool, error) {
	if a.admins == nil {
		return false, nil
	}
	return a.admins.IsAdmin(ctx, who)
}

// forApp has the operator c act for the app that ForAppHeader names, if it
// does.
func (a *Auth) forApp(ctx context.Context, c caller) (caller, error) {
	values := metadata.ValueFromIncomingContext(ctx, ForAppHeader)
	if len(values) == 0 {
		return c, nil
	}
	if len(values) > 1 {
		return caller{}, errs.Wrap(errUnknownApp, "several app headers")
	}
	found, err := a.app(ctx, values[0], nil)
	if err != nil {
		return caller{}, err
	}
	c.AppID = found.ID()
	return c, nil
}

// app looks up the app a header names, counting it against the client's
// address unless clients is nil or the lookup costs no query.
func (a *Auth) app(ctx context.Context, named string, clients Limiter) (*app.App, error) {
	id, err := app.ParseID(named)
	if err != nil {
		return nil, errs.Wrap(errUnknownApp, "malformed app ID")
	}
	if found, ok := a.apps.CachedApp(id); ok {
		return found, nil
	}
	if err := CheckLookup(clients, clientIP(ctx, caller{})); err != nil {
		return nil, err
	}
	found, err := a.apps.App(ctx, id)
	if errors.Is(err, app.ErrNotFound) {
		return nil, errs.Wrap(errUnknownApp, "no such app")
	}
	return found, err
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
	if c.kind == reader {
		return netip.Addr{} // it speaks for no end user, whatever it reports.
	}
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
// with no scope that is not public admits backends and the operator. An
// operator who names an app is admitted where its backend is, and a
// signed-in user whom Admins name where the operator is. A browser proves
// nothing, so it counts as anonymous.
func (a *Auth) authorize(ctx context.Context, scopes ...string) error {
	c := callerOf(ctx)
	if c.kind == anonymous || c.kind == browser {
		return errCredentials
	}
	// mw.Authorize answers PermissionDenied for seal.ErrForbidden.
	if len(scopes) == 0 && (c.kind == signedIn || c.kind == reader) {
		return seal.ErrForbidden
	}
	for _, s := range scopes {
		holder, ok := scopeCallers[s]
		switch {
		case ok && c.kind == holder:
		case s == ScopeBackend && c.kind == reader: // readOnlyKeys let it this far.
		case s == ScopeBackend && c.kind == operator && c.AppID != (uuid.UUID{}):
		case s == ScopeAdmin && c.kind == signedIn && c.admin:
		default:
			return seal.ErrForbidden
		}
	}
	return nil
}

// LogAttrs returns the calling app's ID as app.id, and a signed-in user's as
// user.id, for log records. It returns nil for anonymous callers. An operator
// has those of the app they act for and the user they signed in as.
func LogAttrs(ctx context.Context) []slog.Attr {
	c := callerOf(ctx)
	switch c.kind {
	case browser, backend, reader:
		return []slog.Attr{slog.String("app.id", c.AppID.String())}
	case operator:
		var attrs []slog.Attr
		if c.AppID != (uuid.UUID{}) {
			attrs = append(attrs, slog.String("app.id", c.AppID.String()))
		}
		if c.UserID != (uuid.UUID{}) {
			attrs = append(attrs, slog.String("user.id", c.UserID.String()))
		}
		return attrs
	case signedIn:
		return []slog.Attr{slog.String("app.id", c.AppID.String()), slog.String("user.id", c.UserID.String())}
	}
	return nil
}

// CallerApp returns the app a browser named, a backend key belongs to, a
// user signed in to or an operator acts for. It fails for anonymous callers
// and an operator who acts for none.
func CallerApp(ctx context.Context) (uuid.UUID, error) {
	if c := callerOf(ctx); c.AppID != (uuid.UUID{}) {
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
