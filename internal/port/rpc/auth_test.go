package rpc

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/glot"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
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
	errBroken  = errors.New("database down")
)

// directory knows the shop and backend apps and the key sk_backend, and
// fails for brokenApp and sk_broken.
type directory struct{}

func (directory) App(_ context.Context, id uuid.UUID) (*app.App, error) {
	switch id {
	case shop.ID():
		return shop, nil
	case brokenApp:
		return nil, errBroken
	}
	return nil, app.ErrNotFound
}

func (directory) CachedSecretKey(secret string) (*app.App, bool) {
	if secret == "sk_cached" {
		return backendApp, true
	}
	return nil, false
}

func (directory) BySecretKey(_ context.Context, secret string) (*app.App, error) {
	switch secret {
	case "sk_backend":
		return backendApp, nil
	case "sk_broken":
		return nil, errBroken
	}
	return nil, app.ErrNotFound
}

// signedInAs is whom the access token userToken speaks for; broken.jwt.x
// fails to be looked up.
var signedInAs = session.Identity{AppID: shop.ID(), UserID: uuid.NewV7(), SessionID: uuid.NewV7()}

const userToken = "header.claims.signature"

type authenticator struct{}

func (authenticator) Authenticate(_ context.Context, token string, check func(uuid.UUID) error) (session.Identity, error) {
	switch token {
	case userToken:
		if check != nil {
			if err := check(signedInAs.UserID); err != nil {
				return session.Identity{}, err
			}
		}
		return signedInAs, nil
	case "broken.jwt.x":
		return session.Identity{}, errBroken
	}
	return session.Identity{}, session.ErrInvalidAccessToken
}

func testAuth(token string) *Auth { return NewAuth(directory{}, authenticator{}, token) }

func translations() *glot.Bundle {
	messages, err := Translations()
	if err != nil {
		panic(err)
	}
	return messages
}

// code reads the gRPC code a client would see.
func code(err error) codes.Code { return status.Code(rpc.Public(err)) }

// chain runs handler for method behind ward's middleware, as a request
// with the metadata md reaches it.
func chain(ctx context.Context, a *Auth, clients Limiter, method string, md metadata.MD, req any, handler grpc.UnaryHandler) (any, error) {
	info := &grpc.UnaryServerInfo{FullMethod: method}
	for _, m := range slices.Backward(Middleware(a, clients, slog.New(slog.DiscardHandler), mw.LogConfig{}, translations())) {
		next := handler
		handler = func(ctx context.Context, req any) (any, error) { return m.Unary(ctx, req, info, next) }
	}
	return handler(metadata.NewIncomingContext(ctx, md), req)
}

// call runs the middleware for method and reports the app the handler saw.
func call(t *testing.T, a *Auth, method string, md metadata.MD) (uuid.UUID, error) {
	t.Helper()
	var appID uuid.UUID
	_, err := chain(t.Context(), a, nil, method, md, nil, func(ctx context.Context, _ any) (any, error) {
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
		ctx, err := a.identify(t.Context(), tc.header, nil)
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
		"two credentials": {"authorization": {"Bearer sk_backend", "Bearer sk_backend"}},
		"unknown app":     metadata.Pairs(AppHeader, uuid.NewV7().String()),
		"malformed app":   metadata.Pairs(AppHeader, "other"),
		"repeated app":    {AppHeader: {shop.ID().String(), shop.ID().String()}},
	} {
		if _, err := call(t, a, registerMethod, md); err == nil {
			t.Errorf("%s: a public method accepted a bad credential", name)
		}
	}
	for name, md := range map[string]metadata.MD{
		"key lookup": metadata.Pairs("authorization", "Bearer sk_broken"),
		"app lookup": metadata.Pairs(AppHeader, brokenApp.String()),
	} {
		if _, err := call(t, a, registerMethod, md); !errors.Is(err, errBroken) {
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

const (
	profileMethod = "/ward.account.v1.AccountService/GetProfile"
	getUserMethod = "/ward.user.v1.UserService/GetUser"
)

func bearer(token string) metadata.MD { return metadata.Pairs("authorization", "Bearer "+token) }

func TestSignedInUsers(t *testing.T) {
	a := testAuth(testAdminToken)
	for name, md := range map[string]metadata.MD{
		"a token alone":   bearer(userToken),
		"a token and app": metadata.Pairs("authorization", "Bearer "+userToken, AppHeader, signedInAs.AppID.String()),
	} {
		if id, err := call(t, a, profileMethod, md); err != nil || id != signedInAs.AppID {
			t.Errorf("%s: %v, %v", name, id, err)
		}
	}
	for name, md := range map[string]metadata.MD{
		"a rejected token": bearer("a.b.c"),
		"another app":      metadata.Pairs("authorization", "Bearer "+userToken, AppHeader, uuid.NewV7().String()),
		"a malformed app":  metadata.Pairs("authorization", "Bearer "+userToken, AppHeader, "shop"),
	} {
		if _, err := call(t, a, registerMethod, md); !errors.Is(err, errAccessToken) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := call(t, a, profileMethod, bearer("broken.jwt.x")); !errors.Is(err, errBroken) {
		t.Errorf("a lookup failure was hidden: %v", err)
	}
	ctx, err := a.identify(t.Context(), "Bearer "+userToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	if attrs := LogAttrs(ctx); len(attrs) != 2 || attrs[1].Value.String() != signedInAs.UserID.String() {
		t.Fatalf("log attributes %v", attrs)
	}
}

func TestEachScopeAdmitsItsCallerOnly(t *testing.T) {
	a := testAuth(testAdminToken)
	callers := map[string]metadata.MD{
		"anonymous": {},
		"browser":   metadata.Pairs(AppHeader, shop.ID().String()),
		"backend":   bearer("sk_backend"),
		"operator":  bearer(testAdminToken),
		"user":      bearer(userToken),
	}
	for method, admitted := range map[string]string{adminMethod: "operator", getUserMethod: "backend", profileMethod: "user"} {
		for name, md := range callers {
			_, err := call(t, a, method, md)
			want := codes.PermissionDenied
			switch name {
			case admitted:
				want = codes.OK
			case "anonymous", "browser":
				want = codes.Unauthenticated
			}
			if code(err) != want {
				t.Errorf("%s calling %s: got %v, want %v", name, method, err, want)
			}
		}
	}
	// A method with no access rule is closed to users too.
	if _, err := call(t, a, "/ward.app.v1.AppService/Nope", bearer(userToken)); code(err) != codes.PermissionDenied {
		t.Fatal("a method without an access rule was admitted")
	}
}

func TestIsAccessToken(t *testing.T) {
	for header, want := range map[string]bool{
		"Bearer a.b.c": true, "bearer a.b.c": true, "Bearer sk_a.b.c": false,
		"Bearer abc": false, "Basic a.b.c": false, "a.b.c": false, "": false,
	} {
		if got := IsAccessToken(header); got != want {
			t.Errorf("IsAccessToken(%q) = %v", header, got)
		}
	}
}

func TestLimitBeforeIdentityLookup(t *testing.T) {
	ctx := peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("192.0.2.3"), Port: 1234}})
	if _, err := chain(ctx, testAuth(testAdminToken), limiter{}, registerMethod, bearer("sk_cached"), nil, pass); err != nil {
		t.Fatalf("known backend: %v", err)
	}
	for _, md := range []metadata.MD{metadata.Pairs(AppHeader, uuid.NewV7().String()), bearer("sk_random"), bearer("sk_backend"), bearer(userToken)} {
		_, err := chain(ctx, testAuth(testAdminToken), limiter{}, registerMethod, md, nil, pass)
		if code(err) != codes.ResourceExhausted {
			t.Errorf("lookup for %v: %v", md, err)
		}
	}
}
