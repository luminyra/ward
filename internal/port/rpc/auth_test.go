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
	cachedApp  = app.Restore(uuid.NewV7(), "Cached", nil, app.EmailLinks{}, time.Now())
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
	case backendApp.ID():
		return backendApp, nil
	case brokenApp:
		return nil, errBroken
	}
	return nil, app.ErrNotFound
}

// CachedApp knows cachedApp alone, which App fails for.
func (directory) CachedApp(id uuid.UUID) (*app.App, bool) { return cachedApp, id == cachedApp.ID() }

func (directory) CachedSecretKey(secret string) (*app.App, bool) {
	if secret == "sk_cached" {
		return backendApp, true
	}
	return nil, false
}

func (directory) CachedReadOnlyKey(secret string) (*app.App, bool) {
	return backendApp, secret == "rk_cached"
}

func (directory) ByReadOnlyKey(_ context.Context, secret string) (*app.App, error) {
	if secret == "rk_reader" {
		return backendApp, nil
	}
	return nil, app.ErrNotFound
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

func testAuth(token string) *Auth { return NewAuth(directory{}, authenticator{}, nil, token) }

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
	for _, m := range slices.Backward(Middleware(a, clients, clients, slog.New(slog.DiscardHandler), mw.LogConfig{}, translations())) {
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

// admins knows one administrator: signedInAs while it is true.
type admins struct {
	is  bool
	err error
}

func (a admins) IsAdmin(_ context.Context, who session.Identity) (bool, error) {
	return a.is && who == signedInAs, a.err
}

func TestSignedInOperators(t *testing.T) {
	const backendMethod = "/ward.access.v1.AccessService/ListOrganizations"
	as := func(token string, app ...string) metadata.MD {
		md := bearer(token)
		md.Append(ForAppHeader, app...)
		return md
	}
	yes := NewAuth(directory{}, authenticator{}, admins{is: true}, testAdminToken)
	no := NewAuth(directory{}, authenticator{}, admins{}, testAdminToken)
	other := backendApp.ID()
	for name, tc := range map[string]struct {
		auth   *Auth
		method string
		md     metadata.MD
		app    uuid.UUID
		code   codes.Code
	}{
		"an admin administers":                  {yes, adminMethod, bearer(userToken), signedInAs.AppID, codes.OK},
		"another user does not":                 {no, adminMethod, bearer(userToken), uuid.UUID{}, codes.PermissionDenied},
		"nobody without admins":                 {testAuth(testAdminToken), adminMethod, bearer(userToken), uuid.UUID{}, codes.PermissionDenied},
		"an admin is still a user":              {yes, profileMethod, bearer(userToken), signedInAs.AppID, codes.OK},
		"an admin is no backend by itself":      {yes, backendMethod, bearer(userToken), uuid.UUID{}, codes.PermissionDenied},
		"an admin acts for an app":              {yes, backendMethod, as(userToken, other.String()), other, codes.OK},
		"an admin acting for one administers":   {yes, adminMethod, as(userToken, other.String()), other, codes.OK},
		"an admin acting for one is no user":    {yes, profileMethod, as(userToken, other.String()), uuid.UUID{}, codes.PermissionDenied},
		"another user acts for none":            {no, backendMethod, as(userToken, other.String()), uuid.UUID{}, codes.PermissionDenied},
		"not even their own":                    {no, profileMethod, as(userToken, signedInAs.AppID.String()), uuid.UUID{}, codes.PermissionDenied},
		"the token acts for an app":             {no, backendMethod, as(testAdminToken, other.String()), other, codes.OK},
		"the token alone is no backend":         {no, backendMethod, bearer(testAdminToken), uuid.UUID{}, codes.PermissionDenied},
		"an unknown app":                        {yes, backendMethod, as(userToken, uuid.NewV7().String()), uuid.UUID{}, codes.InvalidArgument},
		"a malformed app":                       {yes, backendMethod, as(testAdminToken, "shop"), uuid.UUID{}, codes.InvalidArgument},
		"two apps":                              {yes, backendMethod, as(userToken, other.String(), other.String()), uuid.UUID{}, codes.InvalidArgument},
		"a backend keeps its own":               {yes, backendMethod, as("sk_backend", shop.ID().String()), other, codes.OK},
		"a browser gains nothing by the header": {yes, backendMethod, metadata.Pairs(AppHeader, shop.ID().String(), ForAppHeader, other.String()), uuid.UUID{}, codes.Unauthenticated},
	} {
		if id, err := call(t, tc.auth, tc.method, tc.md); code(err) != tc.code || id != tc.app {
			t.Errorf("%s: app %v, %v", name, id, err)
		}
	}
	broken := NewAuth(directory{}, authenticator{}, admins{err: errBroken}, testAdminToken)
	for _, md := range []metadata.MD{bearer(userToken), as(userToken, other.String())} {
		if _, err := call(t, broken, adminMethod, md); !errors.Is(err, errBroken) {
			t.Errorf("a lookup failure was hidden: %v", err)
		}
	}
	if _, err := call(t, yes, adminMethod, as(testAdminToken, brokenApp.String())); !errors.Is(err, errBroken) {
		t.Errorf("an app lookup failure was hidden: %v", err)
	}

	ctx := metadata.NewIncomingContext(t.Context(), as(userToken, other.String()))
	ctx, err := yes.identify(ctx, "Bearer "+userToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	if attrs := LogAttrs(ctx); len(attrs) != 2 || attrs[0].Value.String() != other.String() || attrs[1].Value.String() != signedInAs.UserID.String() {
		t.Errorf("log attributes %v", attrs)
	}
}

// An operator's console asks for much at once, so nothing holds them to an
// end user's limit once they are known, until they stop being one.
func TestOperatorsAreNotLimited(t *testing.T) {
	auth := NewAuth(directory{}, checkedAuthenticator{}, admins{is: true}, testAdminToken)
	lookup := "lookup/user/" + signedInAs.UserID.String()
	forApp := bearer(userToken)
	forApp.Append(ForAppHeader, backendApp.ID().String())
	run := func(l Limiter, method string, md metadata.MD) error {
		_, err := chain(t.Context(), auth, l, method, md, nil, pass)
		return err
	}
	if err := run(limiter{}, adminMethod, bearer(userToken)); code(err) != codes.ResourceExhausted {
		t.Fatalf("an unknown user skipped the limit: %v", err)
	}
	if err := run(limiter{lookup: true}, adminMethod, bearer(userToken)); err != nil {
		t.Fatal(err)
	}
	for _, md := range []metadata.MD{bearer(userToken), forApp} {
		if err := run(limiter{}, adminMethod, md); err != nil {
			t.Fatalf("a known operator was limited: %v", err)
		}
	}
	auth.admins = admins{}
	if err := run(limiter{}, adminMethod, bearer(userToken)); code(err) != codes.PermissionDenied && code(err) != codes.ResourceExhausted {
		t.Fatalf("a former operator: %v", err)
	}
	if err := run(limiter{}, profileMethod, bearer(userToken)); code(err) != codes.ResourceExhausted {
		t.Fatalf("a former operator is still not limited: %v", err)
	}
}

// checkedAuthenticator runs the check of the token's user, as sessions do.
type checkedAuthenticator struct{ authenticator }

func (c checkedAuthenticator) Authenticate(ctx context.Context, token string, check func(uuid.UUID) error) (session.Identity, error) {
	if err := check(signedInAs.UserID); err != nil {
		return session.Identity{}, err
	}
	return c.authenticator.Authenticate(ctx, token, check)
}
