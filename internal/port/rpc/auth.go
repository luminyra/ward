package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/netip"
	"strings"
	"uuid"

	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	appbus "github.com/luminyra/ward/internal/application/app"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/domain/app"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// A request carries one of three credentials:
//
//   - Authorization: Bearer sk_... from an app's backend, which acts for
//     that app.
//   - Authorization: Bearer <WARD_ADMIN_TOKEN> from the operator, who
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

// PeerHeader carries the address of the HTTP client. The gateway sets it on
// every request, replacing any value the client sent; ward reads it only
// on calls that came through the gateway.
const PeerHeader = "x-ward-peer"

// ScopeAdmin is required by the operator's management methods.
const ScopeAdmin = "ward.admin"

// secretKeyPrefix tells an app's key from the admin token.
const secretKeyPrefix = "sk_"

type callerKind int

const (
	browser callerKind = iota + 1
	backend
	operator
)

type caller struct {
	kind  callerKind
	appID uuid.UUID
}

type (
	callerKey   struct{}
	clientIPKey struct{}
)

// Auth identifies callers and enforces method scopes.
type Auth struct {
	apps  appbus.QueryBus
	admin [sha256.Size]byte
	// adminEnabled is false when no admin token is configured.
	adminEnabled bool
}

// NewAuth checks app credentials through the app queries. An empty
// adminToken disables the operator credential.
func NewAuth(apps appbus.QueryBus, adminToken string) *Auth {
	return &Auth{apps: apps, admin: sha256.Sum256([]byte(adminToken)), adminEnabled: adminToken != ""}
}

// Middleware returns identification followed by scope checks, in the
// order the server must run them.
func (a *Auth) Middleware() []mw.Server {
	return []mw.Server{{Unary: a.identify}, mw.Authorize(a.authorize)}
}

// identify stores the caller in the context. A request without credentials
// passes through anonymous; a bad credential fails even on a public method.
func (a *Auth) identify(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	c, err := a.caller(ctx)
	if err != nil {
		return nil, err
	}
	if c != nil {
		ctx = context.WithValue(ctx, callerKey{}, *c)
	}
	if ip := clientIP(ctx, c); ip.IsValid() {
		ctx = context.WithValue(ctx, clientIPKey{}, ip)
	}
	return next(ctx, req)
}

func (a *Auth) caller(ctx context.Context) (*caller, error) {
	if values := metadata.ValueFromIncomingContext(ctx, "authorization"); len(values) > 0 {
		if len(values) > 1 {
			return nil, errCredentials
		}
		scheme, token, ok := strings.Cut(values[0], " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || token == "" {
			return nil, errCredentials
		}
		if strings.HasPrefix(token, secretKeyPrefix) {
			found, err := a.apps.AuthenticateSecretKey.Handle(ctx, query.AuthenticateSecretKeyQuery{Secret: token})
			if errors.Is(err, app.ErrNotFound) {
				return nil, errCredentials
			}
			if err != nil {
				return nil, err
			}
			return &caller{kind: backend, appID: found.ID()}, nil
		}
		given := sha256.Sum256([]byte(token))
		if !a.adminEnabled || subtle.ConstantTimeCompare(given[:], a.admin[:]) != 1 {
			return nil, errCredentials
		}
		return &caller{kind: operator}, nil
	}
	values := metadata.ValueFromIncomingContext(ctx, AppHeader)
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > 1 {
		return nil, errUnknownApp
	}
	found, err := a.apps.GetApp.Handle(ctx, query.GetAppQuery{AppID: values[0]})
	if errors.Is(err, app.ErrNotFound) {
		return nil, errUnknownApp
	}
	if err != nil {
		return nil, err
	}
	return &caller{kind: browser, appID: found.ID()}, nil
}

// clientIP finds the end user's address: the one a backend reports, or
// else the address the request came from. A backend that reports none
// has no client address, since its own would stand for all its users.
func clientIP(ctx context.Context, c *caller) netip.Addr {
	if c != nil && c.kind == backend {
		return singleIP(ctx, ClientIPHeader)
	}
	p, ok := peer.FromContext(ctx)
	if !ok {
		return netip.Addr{}
	}
	if _, viaGateway := p.Addr.(rest.LocalAddr); viaGateway {
		return singleIP(ctx, PeerHeader)
	}
	addr, err := netip.ParseAddrPort(p.Addr.String())
	if err != nil {
		return netip.Addr{}
	}
	return addr.Addr().Unmap()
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
	return ip.Unmap()
}

// ClientIP returns the end user's address, or the zero Addr when it is
// unknown.
func ClientIP(ctx context.Context) netip.Addr {
	ip, _ := ctx.Value(clientIPKey{}).(netip.Addr)
	return ip
}

// authorize admits only the operator to ScopeAdmin.
func (a *Auth) authorize(ctx context.Context, scopes ...string) error {
	c, ok := ctx.Value(callerKey{}).(caller)
	if !ok || c.kind == browser {
		return errCredentials
	}
	for _, s := range scopes {
		if s != ScopeAdmin || c.kind != operator {
			return errForbidden
		}
	}
	return nil
}

// CallerApp returns the app a browser named or a backend key belongs to. It
// fails for anonymous and operator callers.
func CallerApp(ctx context.Context) (uuid.UUID, error) {
	if c, ok := ctx.Value(callerKey{}).(caller); ok && c.kind != operator {
		return c.appID, nil
	}
	return uuid.UUID{}, errUnknownApp
}
