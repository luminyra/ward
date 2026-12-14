package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/seal"
	"github.com/luminyra/sl"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/domain/app"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// A request carries one of three credentials:
//
//   - Authorization: Bearer sk_... from an app's backend, which acts for
//     that app.
//   - Authorization: Bearer <admin_token> from the operator, who
//     manages apps.
//   - X-Ward-App: <app ID> from a browser, which names an app but proves
//     nothing. Only public methods accept it.

// AppHeader names the calling app by its ID. The HTTP gateway
// forwards the X-Ward-App header under the same name.
const AppHeader = "x-ward-app"

// ClientIPHeader carries the end user's address on calls from an app's
// backend, which ward would otherwise see as the client. Ward trusts it
// only with a secret key.
const ClientIPHeader = "x-ward-client-ip"

// ScopeAdmin is required by the operator's management methods.
const ScopeAdmin = "ward.admin"

// secretKeyPrefix tells an app's key from the admin token.
const secretKeyPrefix = "sk_"

type callerKind int

const (
	// anonymous is the zero callerKind: a request without credentials.
	anonymous callerKind = iota
	browser
	backend
	operator
)

// caller is who sent a request. The zero caller is anonymous.
type caller struct {
	kind  callerKind
	appID uuid.UUID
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
	// BySecretKey fails with app.ErrNotFound for a key no app has.
	BySecretKey(ctx context.Context, secret string) (*app.App, error)
}

// Auth identifies callers and enforces method scopes.
type Auth struct {
	apps  Directory
	admin [sha256.Size]byte
	// adminEnabled is false when no admin token is configured.
	adminEnabled bool
}

// NewAuth checks app credentials in apps. An empty
// adminToken disables the operator credential.
func NewAuth(apps Directory, adminToken string) *Auth {
	return &Auth{apps: apps, admin: sha256.Sum256([]byte(adminToken)), adminEnabled: adminToken != ""}
}

// Middleware returns ward's RPC middleware in the order the server must
// run it: identify the caller, on public methods too, which need the
// caller's app and address; log the call, with the caller known; check
// access; limit the client's address; and turn domain errors into ward's public ones,
// so the servers return them as they are.
func Middleware(auth *Auth, clients Limiter, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Identify(auth.identify),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(auth.authorize),
		ClientLimit(clients),
		mw.MapErrors(toPublic),
	}
}

// identify stores the caller in the context. A request without credentials
// passes through anonymous; a bad credential fails even on a public method.
func (a *Auth) identify(ctx context.Context, authorization string) (context.Context, error) {
	c, err := a.caller(ctx, authorization)
	if err != nil {
		return nil, err
	}
	if c.kind != anonymous {
		ctx = context.WithValue(ctx, callerKey{}, c)
		// A call through the HTTP gateway names its app in the access log
		// too, which is written outside the call.
		sl.AddRequestAttrs(ctx, LogAttrs(ctx)...)
	}
	if ip := clientIP(ctx, c); ip.IsValid() {
		ctx = context.WithValue(ctx, clientIPKey{}, ip)
	}
	return ctx, nil
}

// caller finds who sent the request. Each refusal says why, for the HTTP
// gateway's debug log, while the client sees one public error.
func (a *Auth) caller(ctx context.Context, authorization string) (caller, error) {
	if authorization != "" {
		scheme, token, ok := strings.Cut(authorization, " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || token == "" {
			return caller{}, errs.Wrap(errCredentials, "malformed authorization header")
		}
		if strings.HasPrefix(token, secretKeyPrefix) {
			found, err := a.apps.BySecretKey(ctx, token)
			if errors.Is(err, app.ErrNotFound) {
				return caller{}, errs.Wrap(errCredentials, "unknown secret key")
			}
			if err != nil {
				return caller{}, err
			}
			return caller{kind: backend, appID: found.ID()}, nil
		}
		given := sha256.Sum256([]byte(token))
		if !a.adminEnabled || subtle.ConstantTimeCompare(given[:], a.admin[:]) != 1 {
			return caller{}, errs.Wrap(errCredentials, "wrong or disabled admin token")
		}
		return caller{kind: operator}, nil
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
	found, err := a.apps.App(ctx, id)
	if errors.Is(err, app.ErrNotFound) {
		return caller{}, errs.Wrap(errUnknownApp, "no such app")
	}
	if err != nil {
		return caller{}, err
	}
	return caller{kind: browser, appID: found.ID()}, nil
}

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
	if !ok {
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

// ClientIP returns the end user's address, or the zero Addr when it is
// unknown.
func ClientIP(ctx context.Context) netip.Addr {
	ip, _ := ctx.Value(clientIPKey{}).(netip.Addr)
	return ip
}

// authorize admits backends and the operator to methods that are not
// public, and only the operator to ScopeAdmin. A browser proves nothing,
// so it counts as anonymous.
func (a *Auth) authorize(ctx context.Context, scopes ...string) error {
	c := callerOf(ctx)
	if c.kind == anonymous || c.kind == browser {
		return errCredentials
	}
	for _, s := range scopes {
		if s != ScopeAdmin || c.kind != operator {
			// mw.Authorize answers PermissionDenied for this error.
			return seal.ErrForbidden
		}
	}
	return nil
}

// LogAttrs returns the calling app's ID as app.id for log records, or nil
// for the operator and anonymous callers.
func LogAttrs(ctx context.Context) []slog.Attr {
	if c := callerOf(ctx); c.kind == browser || c.kind == backend {
		return []slog.Attr{slog.String("app.id", c.appID.String())}
	}
	return nil
}

// CallerApp returns the app a browser named or a backend key belongs to. It
// fails for anonymous and operator callers.
func CallerApp(ctx context.Context) (uuid.UUID, error) {
	if c := callerOf(ctx); c.kind == browser || c.kind == backend {
		return c.appID, nil
	}
	return uuid.UUID{}, errs.Wrap(errUnknownApp, "the caller names no app")
}
