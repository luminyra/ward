package rpc

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/trans/rpc"
	appbus "github.com/luminyra/ward/internal/application/app"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/domain/app"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	testAdminToken = "operator-token-0123456789abcdef-xyz"
	registerMethod = "/ward.user.v1.UserService/Register"
	adminMethod    = "/ward.app.v1.AppService/ListApps"
)

var (
	shop       = app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, time.Now())
	backendApp = app.Restore(uuid.NewV7(), "Backend", nil, app.EmailLinks{}, time.Now())
	brokenApp  = uuid.NewV7()
	broken     = errors.New("database down")
)

type queryFunc[Q, R any] func(context.Context, Q) (R, error)

func (f queryFunc[Q, R]) Handle(ctx context.Context, q Q) (R, error) { return f(ctx, q) }

func testAuth(token string) *Auth {
	return NewAuth(appbus.QueryBus{
		GetApp: queryFunc[query.GetAppQuery, *app.App](func(_ context.Context, q query.GetAppQuery) (*app.App, error) {
			switch q.AppID {
			case shop.ID():
				return shop, nil
			case brokenApp:
				return nil, broken
			}
			return nil, app.ErrNotFound
		}),
		AuthenticateSecretKey: queryFunc[query.AuthenticateSecretKeyQuery, *app.App](func(_ context.Context, q query.AuthenticateSecretKeyQuery) (*app.App, error) {
			switch q.Secret {
			case "sk_backend":
				return backendApp, nil
			case "sk_broken":
				return nil, broken
			}
			return nil, app.ErrNotFound
		}),
	}, token)
}

// code reads the gRPC code a client would see.
func code(err error) codes.Code { return status.Code(rpc.Public(err)) }

// chain runs handler for method behind ward's middleware, as a request
// with the metadata md reaches it.
func chain(ctx context.Context, a *Auth, limits Limits, method string, md metadata.MD, req any, handler grpc.UnaryHandler) (any, error) {
	info := &grpc.UnaryServerInfo{FullMethod: method}
	for _, m := range slices.Backward(Middleware(a, limits, slog.New(slog.DiscardHandler))) {
		next := handler
		handler = func(ctx context.Context, req any) (any, error) { return m.Unary(ctx, req, info, next) }
	}
	return handler(metadata.NewIncomingContext(ctx, md), req)
}

// call runs the middleware for method and reports the app the handler saw.
func call(t *testing.T, a *Auth, method string, md metadata.MD) (uuid.UUID, error) {
	t.Helper()
	var appID uuid.UUID
	_, err := chain(t.Context(), a, Limits{}, method, md, nil, func(ctx context.Context, _ any) (any, error) {
		if id, err := CallerApp(ctx); err == nil {
			appID = id
		}
		return nil, nil
	})
	return appID, err
}

func TestBrowserAndBackendReachPublicMethods(t *testing.T) {
	a := testAuth(testAdminToken)
	if id, err := call(t, a, registerMethod, metadata.Pairs(AppHeader, shop.ID().String())); err != nil || id != shop.ID() {
		t.Fatalf("browser: %v, %v", id, err)
	}
	if id, err := call(t, a, registerMethod, metadata.Pairs("authorization", "Bearer sk_backend")); err != nil || id != backendApp.ID() {
		t.Fatalf("backend: %v, %v", id, err)
	}
	// The key decides the app; the header cannot redirect a backend.
	md := metadata.Pairs("authorization", "bearer sk_backend", AppHeader, shop.ID().String())
	if id, err := call(t, a, registerMethod, md); err != nil || id != backendApp.ID() {
		t.Fatalf("backend with header: %v, %v", id, err)
	}
	if id, err := call(t, a, registerMethod, metadata.MD{}); err != nil || id != (uuid.UUID{}) {
		t.Fatal("an anonymous caller gained an app")
	}
	if id, err := call(t, a, registerMethod, metadata.Pairs("authorization", "Bearer "+testAdminToken)); err != nil || id != (uuid.UUID{}) {
		t.Fatal("the operator gained an app")
	}
}

func TestLogAttrs(t *testing.T) {
	a := testAuth(testAdminToken)
	for name, tc := range map[string]struct {
		header string
		want   string
	}{
		"backend":   {"Bearer sk_backend", backendApp.ID().String()},
		"operator":  {"Bearer " + testAdminToken, ""},
		"anonymous": {"", ""},
	} {
		ctx, err := a.identify(t.Context(), tc.header)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if attrs := LogAttrs(ctx); len(attrs) == 1 && attrs[0].Key == "app.id" {
			got = attrs[0].Value.String()
		}
		if got != tc.want {
			t.Errorf("%s: app.id %q, want %q", name, got, tc.want)
		}
	}
}

func TestBadCredentialsFailEverywhere(t *testing.T) {
	a := testAuth(testAdminToken)
	for name, md := range map[string]metadata.MD{
		"unknown key":     metadata.Pairs("authorization", "Bearer sk_other"),
		"wrong token":     metadata.Pairs("authorization", "Bearer "+testAdminToken+"x"),
		"basic scheme":    metadata.Pairs("authorization", "Basic "+testAdminToken),
		"no scheme":       metadata.Pairs("authorization", testAdminToken),
		"empty bearer":    metadata.Pairs("authorization", "Bearer "),
		"two credentials": metadata.MD{"authorization": {"Bearer sk_backend", "Bearer sk_backend"}},
		"unknown app":     metadata.Pairs(AppHeader, uuid.NewV7().String()),
		"malformed app":   metadata.Pairs(AppHeader, "other"),
		"repeated app":    metadata.MD{AppHeader: {shop.ID().String(), shop.ID().String()}},
	} {
		if _, err := call(t, a, registerMethod, md); err == nil {
			t.Errorf("%s: a public method accepted a bad credential", name)
		}
	}
	for name, md := range map[string]metadata.MD{
		"key lookup": metadata.Pairs("authorization", "Bearer sk_broken"),
		"app lookup": metadata.Pairs(AppHeader, brokenApp.String()),
	} {
		if _, err := call(t, a, registerMethod, md); !errors.Is(err, broken) {
			t.Errorf("%s: a lookup failure was hidden: %v", name, err)
		}
	}
	// Without a configured token nothing is the operator, not even "".
	if _, err := call(t, testAuth(""), adminMethod, metadata.Pairs("authorization", "Bearer x")); code(err) != codes.Unauthenticated {
		t.Fatalf("got %v with the admin API disabled", err)
	}
}

func TestOnlyTheOperatorAdministers(t *testing.T) {
	a := testAuth(testAdminToken)
	if _, err := call(t, a, adminMethod, metadata.Pairs("authorization", "Bearer "+testAdminToken)); err != nil {
		t.Fatalf("operator: %v", err)
	}
	for name, tc := range map[string]struct {
		md   metadata.MD
		code codes.Code
	}{
		"anonymous": {metadata.MD{}, codes.Unauthenticated},
		"browser":   {metadata.Pairs(AppHeader, shop.ID().String()), codes.Unauthenticated},
		"backend":   {metadata.Pairs("authorization", "Bearer sk_backend"), codes.PermissionDenied},
	} {
		if _, err := call(t, a, adminMethod, tc.md); code(err) != tc.code {
			t.Errorf("%s: got %v, want %v", name, err, tc.code)
		}
	}
	if _, err := call(t, a, "/ward.app.v1.AppService/Nope", metadata.Pairs("authorization", "Bearer "+testAdminToken)); code(err) != codes.PermissionDenied {
		t.Fatal("a method without an access rule was admitted")
	}
}

func TestErrorsRevealNoCredential(t *testing.T) {
	_, err := call(t, testAuth(testAdminToken), registerMethod, metadata.Pairs("authorization", "Bearer sk_secret-value"))
	if err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("got %v", err)
	}
}
