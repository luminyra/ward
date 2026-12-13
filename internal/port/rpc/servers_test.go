package rpc

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	appbus "github.com/luminyra/ward/internal/application/app"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	sessioncmd "github.com/luminyra/ward/internal/application/session/command"
	userbus "github.com/luminyra/ward/internal/application/user"
	usercmd "github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// spy records the command it handles and returns resp and err.
type spy[C, R any] struct {
	got   C
	calls int
	resp  R
	err   error
}

func (s *spy[C, R]) Handle(_ context.Context, cmd C) (R, error) {
	s.got, s.calls = cmd, s.calls+1
	return s.resp, s.err
}

// commandSpy records the command it handles and returns err.
type commandSpy[C any] struct{ spy[C, struct{}] }

func (s *commandSpy[C]) Handle(ctx context.Context, cmd C) error {
	_, err := s.spy.Handle(ctx, cmd)
	return err
}

// limiter allows the keys it lists.
type limiter map[string]bool

func (l limiter) Allow(key string) bool { return l[key] }

// shopBrowser is the metadata of a browser request for the shop app.
func shopBrowser() metadata.MD { return metadata.Pairs(AppHeader, shop.ID().String()) }

// serve calls a server method behind ward's middleware, as a request with
// the metadata md reaches it, and returns what the client gets.
func serve[Req, Resp any](t *testing.T, md metadata.MD, limits Limits, method string, handle func(context.Context, Req) (Resp, error), req Req) (Resp, error) {
	t.Helper()
	resp, err := chain(t.Context(), testAuth(testAdminToken), limits, method, md, req, func(ctx context.Context, req any) (any, error) {
		return handle(ctx, req.(Req))
	})
	r, _ := resp.(Resp)
	return r, err
}

func TestUserServer(t *testing.T) {
	register := &commandSpy[usercmd.RegisterCommand]{}
	verify := &commandSpy[usercmd.VerifyEmailCommand]{}
	resend := &commandSpy[usercmd.ResendVerificationEmailCommand]{}
	request := &commandSpy[usercmd.RequestPasswordResetCommand]{}
	reset := &commandSpy[usercmd.ResetPasswordCommand]{}
	server := NewUserServer(userbus.CommandBus{Register: register, VerifyEmail: verify, ResendVerificationEmail: resend, RequestPasswordReset: request, ResetPassword: reset})
	// Mail is limited per address: only ada's is allowed.
	limits := Limits{Mail: limiter{shop.ID().String() + "/ada@example.test": true}}

	calls := map[string]func(md metadata.MD, email string) error{
		"Register": func(md metadata.MD, email string) error {
			_, err := serve(t, md, limits, userv1.UserService_Register_FullMethodName, server.Register,
				&userv1.RegisterRequest{Email: email, Password: "pw", DisplayName: "Ada"})
			return err
		},
		"ResendVerificationEmail": func(md metadata.MD, email string) error {
			_, err := serve(t, md, limits, userv1.UserService_ResendVerificationEmail_FullMethodName, server.ResendVerificationEmail,
				&userv1.ResendVerificationEmailRequest{Email: email})
			return err
		},
		"RequestPasswordReset": func(md metadata.MD, email string) error {
			_, err := serve(t, md, limits, userv1.UserService_RequestPasswordReset_FullMethodName, server.RequestPasswordReset,
				&userv1.RequestPasswordResetRequest{Email: email})
			return err
		},
		"VerifyEmail": func(md metadata.MD, _ string) error {
			_, err := serve(t, md, limits, userv1.UserService_VerifyEmail_FullMethodName, server.VerifyEmail,
				&userv1.VerifyEmailRequest{Token: "tok"})
			return err
		},
		"ResetPassword": func(md metadata.MD, _ string) error {
			_, err := serve(t, md, limits, userv1.UserService_ResetPassword_FullMethodName, server.ResetPassword,
				&userv1.ResetPasswordRequest{Token: "tok", Password: "pw"})
			return err
		},
	}
	for name, call := range calls {
		if err := call(shopBrowser(), " ADA@example.test"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		// A call without an app fails before any limit counts it.
		if err := call(metadata.MD{}, "ada@example.test"); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
	}
	if register.got.AppID != shop.ID() || register.got.Email != " ADA@example.test" || register.got.DisplayName != "Ada" ||
		verify.got.Token != "tok" || resend.got.Email != " ADA@example.test" || request.got.AppID != shop.ID() ||
		reset.got.Token != "tok" || reset.got.Password != "pw" {
		t.Fatal("a server did not pass the request to its command")
	}

	for _, name := range []string{"Register", "ResendVerificationEmail", "RequestPasswordReset"} {
		if err := calls[name](shopBrowser(), "bob@example.test"); code(err) != codes.ResourceExhausted {
			t.Errorf("%s: got %v, want ResourceExhausted", name, err)
		}
	}
	if register.calls != 1 {
		t.Fatal("a limited call reached its command")
	}

	// Failures are translated.
	register.err, verify.err, reset.err = errors.New("database down"), user.ErrInvalidLinkToken, user.ErrInvalidLinkToken
	resend.err, request.err = register.err, register.err
	for name, want := range map[string]codes.Code{
		"Register": codes.Internal, "ResendVerificationEmail": codes.Internal, "RequestPasswordReset": codes.Internal,
		"VerifyEmail": codes.InvalidArgument, "ResetPassword": codes.InvalidArgument,
	} {
		if err := calls[name](shopBrowser(), "ada@example.test"); code(err) != want {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
}

func TestSessionServer(t *testing.T) {
	expires := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tokens := sessioncmd.Tokens{AccessToken: "jwt", AccessTokenExpiresAt: expires, RefreshToken: "rt", RefreshTokenExpiresAt: expires}
	login := &spy[sessioncmd.LoginCommand, sessioncmd.Tokens]{resp: tokens}
	refresh := &spy[sessioncmd.RefreshCommand, sessioncmd.Tokens]{resp: tokens}
	logout := &commandSpy[sessioncmd.LogoutCommand]{}
	server := NewSessionServer(sessionbus.CommandBus{Login: login, Refresh: refresh, Logout: logout})
	limits := Limits{Login: limiter{shop.ID().String() + "/ada@example.test": true}}
	loginAs := func(md metadata.MD, email string) (*sessionv1.Tokens, error) {
		return serve(t, md, limits, sessionv1.SessionService_Login_FullMethodName, server.Login, &sessionv1.LoginRequest{Email: email, Password: "pw"})
	}
	refreshWith := func(md metadata.MD, token string) (*sessionv1.Tokens, error) {
		return serve(t, md, limits, sessionv1.SessionService_Refresh_FullMethodName, server.Refresh, &sessionv1.RefreshRequest{RefreshToken: token})
	}
	logoutWith := func(md metadata.MD, token string) error {
		_, err := serve(t, md, limits, sessionv1.SessionService_Logout_FullMethodName, server.Logout, &sessionv1.LogoutRequest{RefreshToken: token})
		return err
	}

	got, err := loginAs(shopBrowser(), "ada@example.test")
	if err != nil || got.GetAccessToken() != "jwt" || got.GetRefreshToken() != "rt" || !got.GetRefreshTokenExpireTime().AsTime().Equal(expires) ||
		login.got.AppID != shop.ID() || login.got.Password != "pw" {
		t.Fatalf("login: %v, %v", got, err)
	}
	if _, err := loginAs(shopBrowser(), "bob@example.test"); code(err) != codes.ResourceExhausted || login.calls != 1 {
		t.Fatalf("an account over its limit signed in: %v", err)
	}
	login.err = session.ErrInvalidCredentials
	if _, err := loginAs(shopBrowser(), "ada@example.test"); code(err) != codes.Unauthenticated {
		t.Fatalf("login failure: %v", err)
	}

	if got, err := refreshWith(shopBrowser(), "old"); err != nil || refresh.got.RefreshToken != "old" || got.GetAccessToken() != "jwt" {
		t.Fatalf("refresh: %v", err)
	}
	refresh.err = session.ErrInvalidToken
	if _, err := refreshWith(shopBrowser(), "old"); code(err) != codes.Unauthenticated {
		t.Fatalf("refresh failure: %v", err)
	}

	if err := logoutWith(shopBrowser(), "rt"); err != nil || logout.got.RefreshToken != "rt" || logout.got.AppID != shop.ID() {
		t.Fatalf("logout: %v", err)
	}
	logout.err = errors.New("database down")
	if err := logoutWith(shopBrowser(), ""); code(err) != codes.Internal {
		t.Fatalf("logout failure: %v", err)
	}

	for name, call := range map[string]func() error{
		"Login":   func() error { _, err := loginAs(metadata.MD{}, "ada@example.test"); return err },
		"Refresh": func() error { _, err := refreshWith(metadata.MD{}, ""); return err },
		"Logout":  func() error { return logoutWith(metadata.MD{}, "") },
	} {
		if err := call(); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
	}
}

// Malformed IDs are unknown apps and keys, and never reach a use case.
func TestAppServerParsesIDs(t *testing.T) {
	server := NewAppServer(appbus.CommandBus{}, appbus.QueryBus{})
	id := uuid.NewV7().String()
	for name, call := range map[string]func() error{
		"GetApp": func() error { _, err := server.GetApp(t.Context(), &appv1.GetAppRequest{AppId: "nope"}); return err },
		"SetEmailLinks": func() error {
			_, err := server.SetEmailLinks(t.Context(), &appv1.SetEmailLinksRequest{AppId: "nope"})
			return err
		},
		"SetAllowedOrigins": func() error {
			_, err := server.SetAllowedOrigins(t.Context(), &appv1.SetAllowedOriginsRequest{AppId: "nope"})
			return err
		},
		"CreateSecretKey": func() error {
			_, err := server.CreateSecretKey(t.Context(), &appv1.CreateSecretKeyRequest{AppId: "nope"})
			return err
		},
		"ListSecretKeys": func() error {
			_, err := server.ListSecretKeys(t.Context(), &appv1.ListSecretKeysRequest{AppId: "nope"})
			return err
		},
		"RevokeSecretKey": func() error {
			_, err := server.RevokeSecretKey(t.Context(), &appv1.RevokeSecretKeyRequest{AppId: "nope", KeyId: id})
			return err
		},
	} {
		if err := call(); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s: got %v, want app.ErrNotFound", name, err)
		}
	}
	_, err := server.RevokeSecretKey(t.Context(), &appv1.RevokeSecretKeyRequest{AppId: id, KeyId: "nope"})
	if !errors.Is(err, app.ErrSecretKeyNotFound) {
		t.Fatalf("RevokeSecretKey with a malformed key: %v", err)
	}
}

// identifyIP runs identification and returns the client address the
// handler saw.
func identifyIP(t *testing.T, p net.Addr, md metadata.MD) netip.Addr {
	t.Helper()
	ctx := metadata.NewIncomingContext(t.Context(), md)
	if p != nil {
		ctx = peer.NewContext(ctx, &peer.Peer{Addr: p})
	}
	var authorization string
	if values := md.Get("authorization"); len(values) > 0 {
		authorization = values[0]
	}
	ctx, err := testAuth("").identify(ctx, authorization)
	if err != nil {
		t.Fatal(err)
	}
	return ClientIP(ctx)
}

func TestClientIP(t *testing.T) {
	tcp := &net.TCPAddr{IP: net.ParseIP("::ffff:203.0.113.7"), Port: 5000}
	for name, tc := range map[string]struct {
		peer net.Addr
		md   metadata.MD
		want string
	}{
		"gRPC client":            {tcp, metadata.MD{}, "203.0.113.7"},
		"in-process call":        {rest.LocalAddr{}, metadata.MD{}, ""},
		"no peer at all":         {nil, metadata.MD{}, ""},
		"backend reporting":      {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, " 2001:db8::1 "), "2001:db8::1"},
		"backend not reporting":  {tcp, metadata.Pairs("authorization", "Bearer sk_backend"), ""},
		"backend garbled":        {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, "nope"), ""},
		"browser claiming an IP": {tcp, metadata.Pairs(AppHeader, shop.ID().String(), ClientIPHeader, "198.51.100.1"), "203.0.113.7"},
	} {
		got := identifyIP(t, tc.peer, tc.md)
		if (tc.want == "" && got.IsValid()) || (tc.want != "" && got.String() != tc.want) {
			t.Errorf("%s: got %v, want %q", name, got, tc.want)
		}
	}
}

func TestLimitsMiddleware(t *testing.T) {
	limits := Limits{ClientIP: limiter{"203.0.113.7": true}}
	run := func(ip string, c caller) error {
		ctx := t.Context()
		if ip != "" {
			ctx = context.WithValue(ctx, clientIPKey{}, netip.MustParseAddr(ip))
		}
		if c.kind != anonymous {
			ctx = context.WithValue(ctx, callerKey{}, c)
		}
		_, err := limits.Middleware().Unary(ctx, nil, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) { return nil, nil })
		return err
	}
	if err := run("203.0.113.7", caller{}); err != nil {
		t.Fatal(err)
	}
	if err := run("198.51.100.1", caller{}); code(err) != codes.ResourceExhausted {
		t.Fatalf("got %v, want ResourceExhausted", err)
	}
	if err := run("198.51.100.1", caller{kind: operator}); err != nil {
		t.Fatal("the operator was limited")
	}
	if err := run("", caller{}); err != nil {
		t.Fatal("a call without an address was limited")
	}
	if !allow(nil, "anything") {
		t.Fatal("a missing limiter refused")
	}
}

// Wrapping a public error where it is returned records where it happened
// and changes nothing a client sees.
func TestWrappedErrorsLookTheSameToClients(t *testing.T) {
	ctx := context.WithValue(t.Context(), clientIPKey{}, netip.MustParseAddr("203.0.113.7"))
	_, limited := Limits{ClientIP: limiter{}}.Middleware().Unary(ctx, nil, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) { return nil, nil })
	_, noApp := CallerApp(t.Context())
	_, badHeader := testAuth(testAdminToken).caller(t.Context(), "Basic x")
	_, unknownApp := testAuth(testAdminToken).caller(metadata.NewIncomingContext(t.Context(), metadata.Pairs(AppHeader, uuid.NewV7().String())), "")
	for _, tc := range []struct{ got, want error }{
		{limited, errRateLimited}, {noApp, errUnknownApp}, {badHeader, errCredentials}, {unknownApp, errUnknownApp},
	} {
		if !errors.Is(tc.got, tc.want) {
			t.Fatalf("got %v, want %v", tc.got, tc.want)
		}
		got, want := status.Convert(rpc.Public(tc.got)).Proto(), status.Convert(rpc.Public(tc.want)).Proto()
		if !proto.Equal(got, want) {
			t.Errorf("gRPC status: got %v, want %v", got, want)
		}
		if got, want := trans.Public(tc.got), trans.Public(tc.want); !reflect.DeepEqual(got, want) {
			t.Errorf("problem: got %+v, want %+v", got, want)
		}
		e, ok := errors.AsType[*errs.Error](tc.got)
		if !ok || e.Time().IsZero() {
			t.Errorf("%v records no time or stack", tc.got)
			continue
		}
		var frames int
		for range e.Stack() {
			frames++
		}
		if frames == 0 {
			t.Errorf("%v records no stack", tc.got)
		}
	}
}
