package rpc

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/luminyra/trans/rest"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	sessioncmd "github.com/luminyra/ward/internal/application/session/command"
	userbus "github.com/luminyra/ward/internal/application/user"
	usercmd "github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// spy records the command it handles and returns err.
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

// limiter allows the keys it lists.
type limiter map[string]bool

func (l limiter) Allow(key string) bool { return l[key] }

// asBrowser runs identification so the handler sees the context a browser
// request for the shop app would carry.
func asBrowser(t *testing.T, call func(ctx context.Context) error) error {
	t.Helper()
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(AppHeader, "shop"))
	_, err := testAuth("").identify(ctx, nil, &grpc.UnaryServerInfo{}, func(ctx context.Context, _ any) (any, error) {
		return nil, call(ctx)
	})
	return err
}

func TestUserServers(t *testing.T) {
	register := &spy[usercmd.RegisterCommand, struct{}]{}
	verify := &spy[usercmd.VerifyEmailCommand, struct{}]{}
	resend := &spy[usercmd.ResendVerificationEmailCommand, struct{}]{}
	request := &spy[usercmd.RequestPasswordResetCommand, struct{}]{}
	reset := &spy[usercmd.ResetPasswordCommand, struct{}]{}
	bus := userbus.CommandBus{Register: register, VerifyEmail: verify, ResendVerificationEmail: resend, RequestPasswordReset: request, ResetPassword: reset}
	shopKey := shop.ID().String() + "/ada@example.test"
	limits := Limits{Mail: limiter{shopKey: true}}
	registration := NewRegistrationServer(bus, limits)
	verification := NewEmailVerificationServer(bus, limits)
	passwords := NewPasswordResetServer(bus, limits)

	calls := map[string]func(ctx context.Context, email string) error{
		"Register": func(ctx context.Context, email string) error {
			_, err := registration.Register(ctx, &userv1.RegisterRequest{Email: email, Password: "pw", DisplayName: "Ada"})
			return err
		},
		"ResendVerificationEmail": func(ctx context.Context, email string) error {
			_, err := verification.ResendVerificationEmail(ctx, &userv1.ResendVerificationEmailRequest{Email: email})
			return err
		},
		"RequestPasswordReset": func(ctx context.Context, email string) error {
			_, err := passwords.RequestPasswordReset(ctx, &userv1.RequestPasswordResetRequest{Email: email})
			return err
		},
		"VerifyEmail": func(ctx context.Context, _ string) error {
			_, err := verification.VerifyEmail(ctx, &userv1.VerifyEmailRequest{Token: "tok"})
			return err
		},
		"ResetPassword": func(ctx context.Context, _ string) error {
			_, err := passwords.ResetPassword(ctx, &userv1.ResetPasswordRequest{Token: "tok", Password: "pw"})
			return err
		},
	}
	for name, call := range calls {
		if err := asBrowser(t, func(ctx context.Context) error { return call(ctx, " ADA@example.test") }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := call(t.Context(), "ada@example.test"); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
	}
	if register.got.AppID != shop.ID() || register.got.Email != " ADA@example.test" || register.got.DisplayName != "Ada" ||
		verify.got.Token != "tok" || resend.got.Email != " ADA@example.test" || request.got.AppID != shop.ID() ||
		reset.got.Token != "tok" || reset.got.Password != "pw" {
		t.Fatal("a server did not pass the request to its command")
	}

	// Mail is limited per address.
	for _, name := range []string{"Register", "ResendVerificationEmail", "RequestPasswordReset"} {
		err := asBrowser(t, func(ctx context.Context) error { return calls[name](ctx, "bob@example.test") })
		if code(err) != codes.ResourceExhausted {
			t.Errorf("%s: got %v, want ResourceExhausted", name, err)
		}
	}

	// Failures are translated.
	register.err, verify.err, reset.err = errors.New("database down"), user.ErrInvalidToken, user.ErrInvalidToken
	resend.err, request.err = register.err, register.err
	for name, want := range map[string]codes.Code{
		"Register": codes.Internal, "ResendVerificationEmail": codes.Internal, "RequestPasswordReset": codes.Internal,
		"VerifyEmail": codes.InvalidArgument, "ResetPassword": codes.InvalidArgument,
	} {
		err := asBrowser(t, func(ctx context.Context) error { return calls[name](ctx, "ada@example.test") })
		if code(err) != want {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
}

func TestSessionServer(t *testing.T) {
	expires := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tokens := sessioncmd.Tokens{AccessToken: "jwt", AccessTokenExpiresAt: expires, RefreshToken: "rt", RefreshTokenExpiresAt: expires}
	login := &spy[sessioncmd.LoginCommand, sessioncmd.Tokens]{resp: tokens}
	refresh := &spy[sessioncmd.RefreshCommand, sessioncmd.Tokens]{resp: tokens}
	logout := &spy[sessioncmd.LogoutCommand, struct{}]{}
	server := NewSessionServer(sessionbus.CommandBus{Login: login, Refresh: refresh, Logout: logout},
		Limits{Login: limiter{shop.ID().String() + "/ada@example.test": true}})

	var got *sessionv1.Tokens
	err := asBrowser(t, func(ctx context.Context) (err error) {
		got, err = server.Login(ctx, &sessionv1.LoginRequest{Email: "ada@example.test", Password: "pw"})
		return err
	})
	if err != nil || got.GetAccessToken() != "jwt" || got.GetRefreshToken() != "rt" || !got.GetRefreshTokenExpireTime().AsTime().Equal(expires) ||
		login.got.AppID != shop.ID() || login.got.Password != "pw" {
		t.Fatalf("login: %v, %v", got, err)
	}
	if err := asBrowser(t, func(ctx context.Context) error {
		_, err := server.Login(ctx, &sessionv1.LoginRequest{Email: "bob@example.test"})
		return err
	}); code(err) != codes.ResourceExhausted || login.calls != 1 {
		t.Fatalf("an account over its limit signed in: %v", err)
	}
	login.err = session.ErrInvalidCredentials
	if err := asBrowser(t, func(ctx context.Context) error {
		_, err := server.Login(ctx, &sessionv1.LoginRequest{Email: "ada@example.test"})
		return err
	}); code(err) != codes.Unauthenticated {
		t.Fatalf("login failure: %v", err)
	}

	if err := asBrowser(t, func(ctx context.Context) (err error) {
		got, err = server.Refresh(ctx, &sessionv1.RefreshRequest{RefreshToken: "old"})
		return err
	}); err != nil || refresh.got.RefreshToken != "old" || got.GetAccessToken() != "jwt" {
		t.Fatalf("refresh: %v", err)
	}
	refresh.err = session.ErrInvalidToken
	if err := asBrowser(t, func(ctx context.Context) error {
		_, err := server.Refresh(ctx, &sessionv1.RefreshRequest{RefreshToken: "old"})
		return err
	}); code(err) != codes.Unauthenticated {
		t.Fatalf("refresh failure: %v", err)
	}

	if err := asBrowser(t, func(ctx context.Context) error {
		_, err := server.Logout(ctx, &sessionv1.LogoutRequest{RefreshToken: "rt"})
		return err
	}); err != nil || logout.got.RefreshToken != "rt" || logout.got.AppID != shop.ID() {
		t.Fatalf("logout: %v", err)
	}
	logout.err = errors.New("database down")
	if err := asBrowser(t, func(ctx context.Context) error {
		_, err := server.Logout(ctx, &sessionv1.LogoutRequest{})
		return err
	}); code(err) != codes.Internal {
		t.Fatalf("logout failure: %v", err)
	}

	for name, call := range map[string]func() error{
		"Login":   func() error { _, err := server.Login(t.Context(), &sessionv1.LoginRequest{}); return err },
		"Refresh": func() error { _, err := server.Refresh(t.Context(), &sessionv1.RefreshRequest{}); return err },
		"Logout":  func() error { _, err := server.Logout(t.Context(), &sessionv1.LogoutRequest{}); return err },
	} {
		if err := call(); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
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
	var ip netip.Addr
	_, err := testAuth("").identify(ctx, nil, &grpc.UnaryServerInfo{}, func(ctx context.Context, _ any) (any, error) {
		ip = ClientIP(ctx)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ip
}

func TestClientIP(t *testing.T) {
	tcp := &net.TCPAddr{IP: net.ParseIP("::ffff:203.0.113.7"), Port: 5000}
	for name, tc := range map[string]struct {
		peer net.Addr
		md   metadata.MD
		want string
	}{
		"gRPC client":            {tcp, metadata.MD{}, "203.0.113.7"},
		"gRPC with forged peer":  {tcp, metadata.Pairs(PeerHeader, "198.51.100.1"), "203.0.113.7"},
		"through the gateway":    {rest.LocalAddr{}, metadata.Pairs(PeerHeader, "198.51.100.1"), "198.51.100.1"},
		"gateway without a peer": {rest.LocalAddr{}, metadata.MD{}, ""},
		"no peer at all":         {nil, metadata.MD{}, ""},
		"backend reporting":      {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, " 2001:db8::1 "), "2001:db8::1"},
		"backend not reporting":  {tcp, metadata.Pairs("authorization", "Bearer sk_backend"), ""},
		"backend garbled":        {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, "nope"), ""},
		"browser claiming an IP": {tcp, metadata.Pairs(AppHeader, "shop", ClientIPHeader, "198.51.100.1"), "203.0.113.7"},
	} {
		got := identifyIP(t, tc.peer, tc.md)
		if (tc.want == "" && got.IsValid()) || (tc.want != "" && got.String() != tc.want) {
			t.Errorf("%s: got %v, want %q", name, got, tc.want)
		}
	}
}

func TestLimitsMiddleware(t *testing.T) {
	limits := Limits{ClientIP: limiter{"203.0.113.7": true}}
	run := func(ip string, c *caller) error {
		ctx := t.Context()
		if ip != "" {
			ctx = context.WithValue(ctx, clientIPKey{}, netip.MustParseAddr(ip))
		}
		if c != nil {
			ctx = context.WithValue(ctx, callerKey{}, *c)
		}
		_, err := limits.Middleware().Unary(ctx, nil, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) { return nil, nil })
		return err
	}
	if err := run("203.0.113.7", nil); err != nil {
		t.Fatal(err)
	}
	if err := run("198.51.100.1", nil); code(err) != codes.ResourceExhausted {
		t.Fatalf("got %v, want ResourceExhausted", err)
	}
	if err := run("198.51.100.1", &caller{kind: operator}); err != nil {
		t.Fatal("the operator was limited")
	}
	if err := run("", nil); err != nil {
		t.Fatal("a call without an address was limited")
	}
	if !allow(nil, "anything") {
		t.Fatal("a missing limiter refused")
	}
}
