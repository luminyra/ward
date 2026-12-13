package rpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/resil"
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
	limits := Limits{Mail: AccountLimit{PerAccount: limiter{shop.ID().String() + "/ada@example.test": true}}}

	calls := map[string]func(md metadata.MD, email string) error{
		"Register": func(md metadata.MD, email string) error {
			_, err := serve(t, md, limits, userv1.UserService_Register_FullMethodName, server.Register,
				&userv1.RegisterRequest{Email: email, Password: "correct horse battery", DisplayName: "Ada"})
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
	limits := Limits{Login: AccountLimit{PerAccount: limiter{shop.ID().String() + "/ada@example.test": true}}}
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

// keyRecorder allows every key and counts the calls for each.
type keyRecorder map[string]int

func (r keyRecorder) Allow(key string) bool {
	r[key]++
	return true
}

func TestLimitsAccountKey(t *testing.T) {
	login, mail := keyRecorder{}, keyRecorder{}
	limits := Limits{Login: AccountLimit{PerAccount: login}, Mail: AccountLimit{PerAccount: mail}}
	// The middleware reads only the address, so one request type stands in
	// for every method's. The handler validates it as the real ones do.
	call := func(method, email string) error {
		_, err := chain(t.Context(), testAuth(testAdminToken), limits, method, shopBrowser(),
			&sessionv1.LoginRequest{Email: email, Password: "pw"}, func(context.Context, any) (any, error) {
				_, err := user.ParseEmail(email)
				return nil, err
			})
		return err
	}
	methods := map[string]keyRecorder{
		sessionv1.SessionService_Login_FullMethodName:             login,
		userv1.UserService_Register_FullMethodName:                mail,
		userv1.UserService_ResendVerificationEmail_FullMethodName: mail,
		userv1.UserService_RequestPasswordReset_FullMethodName:    mail,
	}

	// A malformed address, however long, reaches the handler, which
	// rejects it, and leaves no key behind.
	huge := strings.Repeat("a", 4<<20) + "@example.test"
	for method := range methods {
		for _, email := range []string{huge, "a@" + strings.Repeat("b", 300) + ".test", "not an address", ""} {
			if err := call(method, email); code(err) != codes.InvalidArgument {
				t.Errorf("%s with %.20q: got %v, want InvalidArgument", method, email, err)
			}
		}
	}
	if len(login) != 0 || len(mail) != 0 {
		t.Fatalf("malformed addresses took keys: %d login, %d mail", len(login), len(mail))
	}

	// Spellings of one address share one key, as users compare them.
	want := shop.ID().String() + "/ada@example.test"
	for method, recorder := range methods {
		for _, email := range []string{"ada@example.test", " Ada@Example.TEST\t", "ADA@EXAMPLE.TEST"} {
			if err := call(method, email); err != nil {
				t.Fatalf("%s with %q: %v", method, email, err)
			}
		}
		if len(recorder) != 1 || recorder[want] == 0 {
			t.Fatalf("%s: got keys %v, want only %q", method, recorder, want)
		}
	}
	if login[want] != 3 || mail[want] != 9 {
		t.Fatalf("got %d login and %d mail calls counted, want 3 and 9", login[want], mail[want])
	}
}

func TestLimitsClientIPKey(t *testing.T) {
	ips := keyRecorder{}
	limits := Limits{ClientIP: ips}
	for _, ip := range []string{
		"203.0.113.7", "203.0.113.8",
		"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", "2001:db8:1:3::1",
	} {
		ctx := context.WithValue(t.Context(), clientIPKey{}, netip.MustParseAddr(ip))
		if _, err := limits.Middleware().Unary(ctx, nil, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
	}
	// IPv4 addresses count one by one, IPv6 ones by their /64.
	want := keyRecorder{"203.0.113.7": 1, "203.0.113.8": 1, "2001:db8:1:2::/64": 2, "2001:db8:1:3::/64": 1}
	if len(ips) != len(want) {
		t.Fatalf("got keys %v, want %v", ips, want)
	}
	for key, n := range want {
		if ips[key] != n {
			t.Fatalf("got keys %v, want %v", ips, want)
		}
	}
}

// A request its handler refuses before looking up the account costs the
// account nothing; one that reaches the account counts, a failed sign-in
// included.
func TestLimitsCountOnlyRequestsThatReachAnAccount(t *testing.T) {
	login, mail := keyRecorder{}, keyRecorder{}
	limits := Limits{Login: AccountLimit{PerAccount: login}, Mail: AccountLimit{PerAccount: mail}}
	key := shop.ID().String() + "/ada@example.test"
	for _, tc := range []struct {
		method string
		req    any
		counts bool
	}{
		{sessionv1.SessionService_Login_FullMethodName, &sessionv1.LoginRequest{Email: "ada@example.test"}, false},
		{sessionv1.SessionService_Login_FullMethodName, &sessionv1.LoginRequest{Email: "ada@example.test", Password: "wrong"}, true},
		{userv1.UserService_Register_FullMethodName, &userv1.RegisterRequest{Email: "ada@example.test", Password: "short"}, false},
		{userv1.UserService_Register_FullMethodName, &userv1.RegisterRequest{Email: "ada@example.test", Password: "ADA@example.test"}, false},
		{userv1.UserService_Register_FullMethodName, &userv1.RegisterRequest{Email: "ada@example.test", Password: "correct horse battery"}, true},
	} {
		recorder := mail
		if tc.method == sessionv1.SessionService_Login_FullMethodName {
			recorder = login
		}
		before := recorder[key]
		if _, err := chain(t.Context(), testAuth(testAdminToken), limits, tc.method, shopBrowser(), tc.req,
			func(context.Context, any) (any, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
		if counted := recorder[key] > before; counted != tc.counts {
			t.Errorf("%s %v: counted %v, want %v", tc.method, tc.req, counted, tc.counts)
		}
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

// accountLimit returns an AccountLimit of keyed limiters with these
// configurations.
func accountLimit(t *testing.T, perSource, perAccount resil.LimiterConfig) AccountLimit {
	t.Helper()
	source, err := resil.NewKeyedLimiter(perSource, 1000)
	if err != nil {
		t.Fatal(err)
	}
	account, err := resil.NewKeyedLimiter(perAccount, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return AccountLimit{PerSource: source, PerAccount: account}
}

func TestAccountLimitsPerSourceAndPerAccount(t *testing.T) {
	newLimits := func(t *testing.T) Limits {
		return Limits{Login: accountLimit(t,
			resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 10}, resil.LimiterConfig{Rate: 50, Per: time.Hour, Burst: 50})}
	}
	// login signs in from addr, as a browser or, with md, otherwise, and
	// accepts only the right password.
	login := func(t *testing.T, limits Limits, addr string, md metadata.MD, password string) codes.Code {
		t.Helper()
		ctx := t.Context()
		if addr != "" {
			ctx = peer.NewContext(ctx, &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP(addr), Port: 5000}})
		}
		_, err := chain(ctx, testAuth(testAdminToken), limits, sessionv1.SessionService_Login_FullMethodName, md,
			&sessionv1.LoginRequest{Email: "ada@example.test", Password: password}, func(context.Context, any) (any, error) {
				if password != "right password" {
					return nil, session.ErrInvalidCredentials
				}
				return &sessionv1.Tokens{}, nil
			})
		return code(err)
	}

	t.Run("one source is stopped and the owner still signs in", func(t *testing.T) {
		limits := newLimits(t)
		for i := range 30 {
			want := codes.Unauthenticated
			if i >= 10 {
				want = codes.ResourceExhausted
			}
			if got := login(t, limits, "203.0.113.1", shopBrowser(), "guess"); got != want {
				t.Fatalf("guess %d: got %v, want %v", i+1, got, want)
			}
		}
		if got := login(t, limits, "198.51.100.7", shopBrowser(), "right password"); got != codes.OK {
			t.Fatalf("the owner was locked out: %v", got)
		}
	})

	t.Run("a /64 counts as one source", func(t *testing.T) {
		limits := newLimits(t)
		for i := range 11 {
			got := login(t, limits, fmt.Sprintf("2001:db8:1:2::%x", i+1), shopBrowser(), "guess")
			if want := codes.Unauthenticated; i == 10 {
				if got != codes.ResourceExhausted {
					t.Fatalf("an 11th address in the /64 was not stopped: %v", got)
				}
			} else if got != want {
				t.Fatalf("guess %d: %v", i+1, got)
			}
		}
	})

	t.Run("many sources are stopped together", func(t *testing.T) {
		limits := newLimits(t)
		guesses := 0
		for source := range 10 {
			for range 10 {
				if login(t, limits, fmt.Sprintf("192.0.2.%d", source+1), shopBrowser(), "guess") == codes.Unauthenticated {
					guesses++
				}
			}
		}
		if guesses != 50 {
			t.Fatalf("%d guesses got through, want the account's 50", guesses)
		}
		if got := login(t, limits, "198.51.100.7", shopBrowser(), "right password"); got != codes.ResourceExhausted {
			t.Fatalf("a fresh source after the account's budget: %v", got)
		}
	})

	t.Run("a backend without client addresses counts per account", func(t *testing.T) {
		limits := newLimits(t)
		backend := metadata.Pairs("authorization", "Bearer sk_backend")
		for i := range 51 {
			got := login(t, limits, "203.0.113.9", backend, "guess")
			if want := codes.Unauthenticated; i == 50 {
				if got != codes.ResourceExhausted {
					t.Fatalf("the account's budget did not hold: %v", got)
				}
			} else if got != want {
				t.Fatalf("guess %d: %v", i+1, got)
			}
		}
	})
}

// Concurrent calls from many sources share the buckets safely.
func TestAccountLimitsConcurrently(t *testing.T) {
	limits := Limits{Mail: accountLimit(t,
		resil.LimiterConfig{Rate: 5, Per: time.Hour, Burst: 3}, resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 6})}
	var mu sync.Mutex
	allowed := 0
	var wg sync.WaitGroup
	for source := range 8 {
		for range 4 {
			wg.Go(func() {
				ctx := peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, byte(source+1)), Port: 5000}})
				_, err := chain(ctx, testAuth(testAdminToken), limits, userv1.UserService_RequestPasswordReset_FullMethodName, shopBrowser(),
					&userv1.RequestPasswordResetRequest{Email: "ada@example.test"}, func(context.Context, any) (any, error) { return nil, nil })
				if err == nil {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	if allowed != 6 {
		t.Fatalf("%d emails were allowed, want the address's burst of 6", allowed)
	}
}
