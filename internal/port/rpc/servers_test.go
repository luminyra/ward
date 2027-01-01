package rpc

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/inproc"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/sessions"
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

// spy records the last call of a use case and returns err.
type spy struct {
	call   string
	args   []any
	calls  int
	tokens sessions.Tokens
	err    error
}

func (s *spy) record(call string, args ...any) error {
	s.call, s.args, s.calls = call, args, s.calls+1
	return s.err
}

func (s *spy) Register(_ context.Context, r accounts.Registration) error {
	return s.record("Register", r)
}

func (s *spy) VerifyEmail(_ context.Context, v accounts.EmailVerification) error {
	return s.record("VerifyEmail", v)
}

func (s *spy) ResendVerificationEmail(_ context.Context, appID uuid.UUID, email string) error {
	return s.record("ResendVerificationEmail", appID, email)
}

func (s *spy) RequestPasswordReset(_ context.Context, appID uuid.UUID, email string) error {
	return s.record("RequestPasswordReset", appID, email)
}

func (s *spy) ResetPassword(_ context.Context, r accounts.PasswordReset) error {
	return s.record("ResetPassword", r)
}

func (s *spy) ConfirmEmailChange(_ context.Context, l accounts.MailedLink) error {
	return s.record("ConfirmEmailChange", l)
}

func (s *spy) Login(_ context.Context, c sessions.Credentials) (sessions.Tokens, error) {
	return s.tokens, s.record("Login", c)
}

func (s *spy) Refresh(_ context.Context, appID uuid.UUID, token string, _ ...sessions.RefreshOption) (sessions.Tokens, error) {
	return s.tokens, s.record("Refresh", appID, token)
}

func (s *spy) Logout(_ context.Context, appID uuid.UUID, token string) error {
	return s.record("Logout", appID, token)
}

// limiter allows the keys it lists.
type limiter map[string]bool

func (l limiter) Allow(key string) bool { return l[key] }

// shopBrowser is the metadata of a browser request for the shop app.
func shopBrowser() metadata.MD { return metadata.Pairs(AppHeader, shop.ID().String()) }

// serve calls a server method behind ward's middleware, as a request with
// the metadata md reaches it, and returns what the client gets.
func serve[Req, Resp any](t *testing.T, md metadata.MD, method string, handle func(context.Context, Req) (Resp, error), req Req) (Resp, error) {
	t.Helper()
	resp, err := chain(t.Context(), testAuth(testAdminToken), nil, method, md, req, func(ctx context.Context, req any) (any, error) {
		return handle(ctx, req.(Req))
	})
	r, _ := resp.(Resp)
	return r, err
}

func TestUserServer(t *testing.T) {
	used := &spy{}
	server := NewUserServer(used, nil, nil, nil)
	id := shop.ID()
	for name, tc := range map[string]struct {
		call func(md metadata.MD) error
		want []any
		// fails is the error of the use case and what the client gets.
		fails error
		code  codes.Code
	}{
		"Register": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_Register_FullMethodName, server.Register,
					&userv1.RegisterRequest{Email: " ada@example.test", Password: "correct horse battery", DisplayName: "Ada"})
				return err
			},
			want:  []any{accounts.Registration{AppID: id, Email: " ada@example.test", Password: "correct horse battery", DisplayName: "Ada"}},
			fails: errors.New("database down"), code: codes.Internal,
		},
		"VerifyEmail": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_VerifyEmail_FullMethodName, server.VerifyEmail,
					&userv1.VerifyEmailRequest{Token: "tok", Password: "pw", DiscardCredentials: true})
				return err
			},
			want: []any{accounts.EmailVerification{AppID: id, Token: "tok", Password: "pw", Discard: true}}, fails: user.ErrInvalidLinkToken, code: codes.InvalidArgument,
		},
		"ResendVerificationEmail": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_ResendVerificationEmail_FullMethodName, server.ResendVerificationEmail,
					&userv1.ResendVerificationEmailRequest{Email: "ada@example.test"})
				return err
			},
			want: []any{id, "ada@example.test"}, fails: errRateLimited, code: codes.ResourceExhausted,
		},
		"RequestPasswordReset": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_RequestPasswordReset_FullMethodName, server.RequestPasswordReset,
					&userv1.RequestPasswordResetRequest{Email: "ada@example.test"})
				return err
			},
			want: []any{id, "ada@example.test"}, fails: errors.New("database down"), code: codes.Internal,
		},
		"ResetPassword": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_ResetPassword_FullMethodName, server.ResetPassword,
					&userv1.ResetPasswordRequest{Token: "tok", Password: "pw"})
				return err
			},
			want: []any{accounts.PasswordReset{AppID: id, Token: "tok", Password: "pw"}}, fails: user.ErrInvalidLinkToken, code: codes.InvalidArgument,
		},
		"ConfirmEmailChange": {
			call: func(md metadata.MD) error {
				_, err := serve(t, md, userv1.UserService_ConfirmEmailChange_FullMethodName, server.ConfirmEmailChange,
					&userv1.ConfirmEmailChangeRequest{Token: "tok", Password: "pw"})
				return err
			},
			want: []any{accounts.MailedLink{AppID: id, Token: "tok", Password: "pw"}}, fails: user.ErrInvalidLinkToken, code: codes.InvalidArgument,
		},
	} {
		used.err = nil
		if err := tc.call(shopBrowser()); err != nil || used.call != name || !reflect.DeepEqual(used.args, tc.want) {
			t.Errorf("%s: %v; called %s with %v, want %v", name, err, used.call, used.args, tc.want)
		}
		before := used.calls
		if err := tc.call(metadata.MD{}); !errors.Is(err, errUnknownApp) || used.calls != before {
			t.Errorf("%s without an app: %v", name, err)
		}
		used.err = tc.fails
		if err := tc.call(shopBrowser()); code(err) != tc.code {
			t.Errorf("%s: got %v, want %v", name, err, tc.code)
		}
	}
}

func TestSessionServer(t *testing.T) {
	expires := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	used := &spy{tokens: sessions.Tokens{AccessToken: "jwt", AccessTokenExpiresAt: expires, RefreshToken: "rt", RefreshTokenExpiresAt: expires}}
	server := NewSessionServer(used)
	login := func(md metadata.MD) (*sessionv1.Tokens, error) {
		return serve(t, md, sessionv1.SessionService_Login_FullMethodName, server.Login, &sessionv1.LoginRequest{
			Identifier: "ada@example.test", Password: "pw",
			Device: &sessionv1.Device{DeviceId: "d-1", Platform: "macos", Name: "Mac", Model: "Mac16,1", AppVersion: "2.0"},
		})
	}
	refresh := func(md metadata.MD) (*sessionv1.Tokens, error) {
		return serve(t, md, sessionv1.SessionService_Refresh_FullMethodName, server.Refresh, &sessionv1.RefreshRequest{RefreshToken: "old"})
	}
	logout := func(md metadata.MD) error {
		_, err := serve(t, md, sessionv1.SessionService_Logout_FullMethodName, server.Logout, &sessionv1.LogoutRequest{RefreshToken: "rt"})
		return err
	}

	got, err := login(shopBrowser())
	if err != nil || got.GetAccessToken() != "jwt" || got.GetRefreshToken() != "rt" || !got.GetRefreshTokenExpireTime().AsTime().Equal(expires) ||
		!reflect.DeepEqual(used.args, []any{sessions.Credentials{AppID: shop.ID(), Identifier: "ada@example.test", Password: "pw",
			Device: session.Device{ID: "d-1", Platform: session.MacOS, Name: "Mac", Model: "Mac16,1", AppVersion: "2.0"}}}) {
		t.Fatalf("login: %v, %v", got, err)
	}
	if got, err := refresh(shopBrowser()); err != nil || got.GetAccessToken() != "jwt" || !reflect.DeepEqual(used.args, []any{shop.ID(), "old"}) {
		t.Fatalf("refresh: %v", err)
	}
	if err := logout(shopBrowser()); err != nil || used.call != "Logout" || !reflect.DeepEqual(used.args, []any{shop.ID(), "rt"}) {
		t.Fatalf("logout: %v", err)
	}

	for _, tc := range []struct {
		err  error
		call func() error
		code codes.Code
	}{
		{session.ErrInvalidCredentials, func() error { _, err := login(shopBrowser()); return err }, codes.Unauthenticated},
		{session.ErrSignInRejected, func() error { _, err := login(shopBrowser()); return err }, codes.AlreadyExists},
		{errRateLimited, func() error { _, err := login(shopBrowser()); return err }, codes.ResourceExhausted},
		{session.ErrInvalidToken, func() error { _, err := refresh(shopBrowser()); return err }, codes.Unauthenticated},
		{errors.New("database down"), func() error { return logout(shopBrowser()) }, codes.Internal},
	} {
		used.err = tc.err
		if err := tc.call(); code(err) != tc.code {
			t.Errorf("%v: got %v, want %v", tc.err, err, tc.code)
		}
	}

	for name, call := range map[string]func() error{
		"Login":   func() error { _, err := login(metadata.MD{}); return err },
		"Refresh": func() error { _, err := refresh(metadata.MD{}); return err },
		"Logout":  func() error { return logout(metadata.MD{}) },
	} {
		if err := call(); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
	}
}

// Malformed IDs are unknown apps and keys, and never reach a use case.
func TestAppServerParsesIDs(t *testing.T) {
	server := NewAppServer(nil, noIcon, testDefaults)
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
	ctx, err := testAuth("").identify(ctx, authorization, nil)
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
		"in-process call":        {inproc.Addr{}, metadata.MD{}, ""},
		"no peer at all":         {nil, metadata.MD{}, ""},
		"backend reporting":      {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, " 2001:db8::1 "), "2001:db8::1"},
		"backend not reporting":  {tcp, metadata.Pairs("authorization", "Bearer sk_backend"), ""},
		"backend garbled":        {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, "nope"), ""},
		"backend with a zone":    {tcp, metadata.Pairs("authorization", "Bearer sk_backend", ClientIPHeader, "fe80::1%"+strings.Repeat("z", 1<<16)), "fe80::1"},
		"peer with a zone":       {&net.TCPAddr{IP: net.ParseIP("fe80::1"), Port: 5000, Zone: "en0"}, metadata.MD{}, "fe80::1"},
		"browser claiming an IP": {tcp, metadata.Pairs(AppHeader, shop.ID().String(), ClientIPHeader, "198.51.100.1"), "203.0.113.7"},
	} {
		got := identifyIP(t, tc.peer, tc.md)
		if (tc.want == "" && got.IsValid()) || (tc.want != "" && got.String() != tc.want) {
			t.Errorf("%s: got %v, want %q", name, got, tc.want)
		}
	}
}

// Wrapping a public error where it is returned records where it happened
// and changes nothing a client sees.
func TestWrappedErrorsLookTheSameToClients(t *testing.T) {
	ctx := context.WithValue(t.Context(), clientIPKey{}, netip.MustParseAddr("203.0.113.7"))
	_, limited := ClientLimit(limiter{}, nil).Unary(ctx, nil, &grpc.UnaryServerInfo{}, pass)
	_, noApp := CallerApp(t.Context())
	_, badHeader := testAuth(testAdminToken).caller(t.Context(), "Basic x", nil)
	_, unknownApp := testAuth(testAdminToken).caller(metadata.NewIncomingContext(t.Context(), metadata.Pairs(AppHeader, uuid.NewV7().String())), "", nil)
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
