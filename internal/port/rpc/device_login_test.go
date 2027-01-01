package rpc

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

func (s *spy) BeginDeviceLogin(_ context.Context, appID uuid.UUID, method devicelogin.Method, device session.Device) (sessions.BegunDeviceLogin, error) {
	return sessions.BegunDeviceLogin{Code: "code", Secret: "secret", ExpiresAt: time.Unix(90, 0)}, s.record("BeginDeviceLogin", appID, method, device)
}

func (s *spy) DeviceLogin(_ context.Context, appID uuid.UUID, secret string) (sessions.DeviceLoginStatus, error) {
	return sessions.DeviceLoginStatus{State: devicelogin.Claimed, Name: "Ada", Number: 47, ExpiresAt: time.Unix(90, 0)}, s.record("DeviceLogin", appID, secret)
}

func (s *spy) SignInWithDevice(_ context.Context, c sessions.DeviceCredentials) (sessions.Tokens, error) {
	return s.tokens, s.record("SignInWithDevice", c)
}

func (s *spy) CancelDeviceLogin(_ context.Context, appID uuid.UUID, secret string) error {
	return s.record("CancelDeviceLogin", appID, secret)
}

func (o ownAccount) ClaimDeviceLogin(_ context.Context, who session.Identity, code string) (sessions.ClaimedDeviceLogin, error) {
	return sessions.ClaimedDeviceLogin{
		State: devicelogin.Claimed, Method: devicelogin.Scan, Device: session.Device{Platform: session.MacOS, Name: "Ada's Mac"},
		SameNetwork: true, Numbers: []int{12, 47, 83}, CreatedAt: time.Unix(30, 0), ExpiresAt: time.Unix(90, 0),
	}, o.record("ClaimDeviceLogin", who, code)
}

func (o ownAccount) ApproveDeviceLogin(_ context.Context, who session.Identity, code string, number int) (string, error) {
	return "completion", o.record("ApproveDeviceLogin", who, code, number)
}

func (o ownAccount) RefuseDeviceLogin(_ context.Context, who session.Identity, code string) error {
	return o.record("RefuseDeviceLogin", who, code)
}

func (r appsSpy) SetDeviceLogin(_ context.Context, id uuid.UUID, on bool) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, time.Now())
	a.SetDeviceLogin(on)
	return a, r.record("SetDeviceLogin", id, on)
}

func TestSessionServerSignsInFromAnotherDevice(t *testing.T) {
	used := &spy{tokens: sessions.Tokens{AccessToken: "access"}}
	s := NewSessionServer(used)

	begun, err := serve(t, shopBrowser(), sessionv1.SessionService_BeginDeviceLogin_FullMethodName, s.BeginDeviceLogin,
		&sessionv1.BeginDeviceLoginRequest{Method: "scan", Device: &sessionv1.Device{Platform: "macos"}})
	expect(t, used, "BeginDeviceLogin", err)
	if begun.GetCode() != "code" || begun.GetSecret() != "secret" || begun.GetExpireTime().GetSeconds() != 90 ||
		!slices.Equal(used.args, []any{shop.ID(), devicelogin.Scan, session.Device{Platform: session.MacOS}}) {
		t.Fatalf("got %v from %v", begun, used.args)
	}
	status, err := serve(t, shopBrowser(), sessionv1.SessionService_GetDeviceLogin_FullMethodName, s.GetDeviceLogin,
		&sessionv1.GetDeviceLoginRequest{Secret: "secret"})
	expect(t, used, "DeviceLogin", err)
	if status.GetState() != "claimed" || status.GetDisplayName() != "Ada" || status.GetNumber() != 47 || status.GetExpireTime().GetSeconds() != 90 {
		t.Fatalf("got %v", status)
	}
	tokens, err := serve(t, shopBrowser(), sessionv1.SessionService_SignInWithDevice_FullMethodName, s.SignInWithDevice,
		&sessionv1.SignInWithDeviceRequest{Secret: "secret", Completion: "completion"})
	expect(t, used, "SignInWithDevice", err)
	if c := used.args[0]; tokens.GetAccessToken() != "access" || c != (sessions.DeviceCredentials{AppID: shop.ID(), Secret: "secret", Completion: "completion"}) {
		t.Fatalf("got %v from %v", tokens, c)
	}
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_CancelDeviceLogin_FullMethodName, s.CancelDeviceLogin,
		&sessionv1.CancelDeviceLoginRequest{Secret: "secret"})
	expect(t, used, "CancelDeviceLogin", err)

	refuses := func(name string, md metadata.MD) {
		t.Helper()
		_, begin := serve(t, md, sessionv1.SessionService_BeginDeviceLogin_FullMethodName, s.BeginDeviceLogin, &sessionv1.BeginDeviceLoginRequest{})
		_, get := serve(t, md, sessionv1.SessionService_GetDeviceLogin_FullMethodName, s.GetDeviceLogin, &sessionv1.GetDeviceLoginRequest{})
		_, signIn := serve(t, md, sessionv1.SessionService_SignInWithDevice_FullMethodName, s.SignInWithDevice, &sessionv1.SignInWithDeviceRequest{})
		_, cancel := serve(t, md, sessionv1.SessionService_CancelDeviceLogin_FullMethodName, s.CancelDeviceLogin, &sessionv1.CancelDeviceLoginRequest{})
		if begin == nil || get == nil || signIn == nil || cancel == nil {
			t.Errorf("%s: %v, %v, %v, %v", name, begin, get, signIn, cancel)
		}
	}
	refuses("without an app", metadata.MD{})
	used.err = errors.New("database down")
	refuses("a failure", shopBrowser())
}

func TestAccountServerApprovesDevices(t *testing.T) {
	used := &spy{}
	own := ownAccount{spy: used}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	claimed, err := serve(t, md, accountv1.AccountService_ClaimDeviceLogin_FullMethodName, s.ClaimDeviceLogin, &accountv1.ClaimDeviceLoginRequest{Code: "code"})
	expect(t, used, "ClaimDeviceLogin", err)
	if claimed.GetState() != "claimed" || claimed.GetMethod() != "scan" || claimed.GetDevice().GetName() != "Ada's Mac" || !claimed.GetSameNetwork() ||
		!slices.Equal(claimed.GetNumbers(), []int32{12, 47, 83}) || claimed.GetCreateTime().GetSeconds() != 30 || claimed.GetExpireTime().GetSeconds() != 90 {
		t.Fatalf("got %v", claimed)
	}
	approved, err := serve(t, md, accountv1.AccountService_ApproveDeviceLogin_FullMethodName, s.ApproveDeviceLogin,
		&accountv1.ApproveDeviceLoginRequest{Code: "code", Number: 47})
	expect(t, used, "ApproveDeviceLogin", err)
	if approved.GetCompletion() != "completion" || !slices.Equal(used.args, []any{signedInAs, "code", 47}) {
		t.Fatalf("got %v from %v", approved, used.args)
	}
	_, err = serve(t, md, accountv1.AccountService_RefuseDeviceLogin_FullMethodName, s.RefuseDeviceLogin, &accountv1.RefuseDeviceLoginRequest{Code: "code"})
	expect(t, used, "RefuseDeviceLogin", err)

	used.err = errors.New("database down")
	fails(t, md, accountv1.AccountService_ClaimDeviceLogin_FullMethodName, s.ClaimDeviceLogin, &accountv1.ClaimDeviceLoginRequest{})
	fails(t, md, accountv1.AccountService_ApproveDeviceLogin_FullMethodName, s.ApproveDeviceLogin, &accountv1.ApproveDeviceLoginRequest{})
	fails(t, md, accountv1.AccountService_RefuseDeviceLogin_FullMethodName, s.RefuseDeviceLogin, &accountv1.RefuseDeviceLoginRequest{})
	used.err = nil
	// Nobody but a signed-in user approves: no browser, backend or operator.
	for name, md := range map[string]metadata.MD{
		"browser": shopBrowser(), "backend": bearer("sk_backend"), "operator": bearer(testAdminToken), "nobody": {},
	} {
		for method, call := range map[string]func() error{
			accountv1.AccountService_ClaimDeviceLogin_FullMethodName: func() error {
				_, err := serve(t, md, accountv1.AccountService_ClaimDeviceLogin_FullMethodName, s.ClaimDeviceLogin, &accountv1.ClaimDeviceLoginRequest{Code: "code"})
				return err
			},
			accountv1.AccountService_ApproveDeviceLogin_FullMethodName: func() error {
				_, err := serve(t, md, accountv1.AccountService_ApproveDeviceLogin_FullMethodName, s.ApproveDeviceLogin, &accountv1.ApproveDeviceLoginRequest{Code: "code"})
				return err
			},
			accountv1.AccountService_RefuseDeviceLogin_FullMethodName: func() error {
				_, err := serve(t, md, accountv1.AccountService_RefuseDeviceLogin_FullMethodName, s.RefuseDeviceLogin, &accountv1.RefuseDeviceLoginRequest{Code: "code"})
				return err
			},
		} {
			before := used.calls
			if err := call(); err == nil || used.calls != before {
				t.Errorf("%s reached %s: %v", name, method, err)
			}
		}
	}
}

func TestAppServerSetsDeviceLogin(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	set, err := s.SetDeviceLogin(t.Context(), &appv1.SetDeviceLoginRequest{AppId: shop.ID().String(), Enabled: true})
	expect(t, used, "SetDeviceLogin", err)
	if !set.GetDeviceLogin() {
		t.Fatalf("got %v", set)
	}
	if _, err := s.SetDeviceLogin(t.Context(), &appv1.SetDeviceLoginRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetDeviceLogin(t.Context(), &appv1.SetDeviceLoginRequest{AppId: shop.ID().String()}); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

func TestDeviceLoginErrors(t *testing.T) {
	for failure, want := range map[error]error{devicelogin.ErrInvalid: errDeviceLogin, devicelogin.ErrMismatch: errDeviceNumber} {
		if got := toPublic(failure); !errors.Is(got, want) {
			t.Errorf("%v: got %v", failure, got)
		}
	}
}

// Asking how a sign-in stands has a budget of its own.
func TestWaitingDevicesHaveTheirOwnLimit(t *testing.T) {
	clients, waiting := keyRecorder{}, keyRecorder{}
	limit := ClientLimit(clients, waiting)
	for _, method := range []string{sessionv1.SessionService_GetDeviceLogin_FullMethodName, sessionv1.SessionService_Login_FullMethodName} {
		if _, err := limit.Unary(from(t, "203.0.113.7"), nil, &grpc.UnaryServerInfo{FullMethod: method}, pass); err != nil {
			t.Fatal(err)
		}
	}
	if clients["203.0.113.7"] != 1 || waiting["203.0.113.7"] != 1 {
		t.Fatalf("got %v and %v", clients, waiting)
	}
	_, err := ClientLimit(nil, limiter{}).Unary(from(t, "203.0.113.7"), nil,
		&grpc.UnaryServerInfo{FullMethod: sessionv1.SessionService_GetDeviceLogin_FullMethodName}, pass)
	if code(err) != codes.ResourceExhausted {
		t.Fatalf("got %v", err)
	}
}

func TestDeviceLoginLimit(t *testing.T) {
	addresses := keyRecorder{}
	limit := DeviceLoginLimit{PerAddress: counted(addresses)}
	for _, ip := range []string{"203.0.113.7", ""} {
		if err := limit.AllowBegin(from(t, ip)); err != nil {
			t.Fatal(err)
		}
	}
	if len(addresses) != 1 || addresses["203.0.113.7"] != 1 {
		t.Fatalf("got %v", addresses)
	}
	limit.PerAddress = counted(limiter{})
	if err := limit.AllowBegin(from(t, "203.0.113.7")); !errors.Is(err, errRateLimited) {
		t.Fatalf("got %v", err)
	}
}

// An app that is cached costs no lookup, and so none of the address's budget.
func TestCachedAppsCostNoLookup(t *testing.T) {
	ctx := peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 5000}})
	named := func(id uuid.UUID) (caller, error) {
		return testAuth("").caller(metadata.NewIncomingContext(ctx, metadata.Pairs(AppHeader, id.String())), "", limiter{})
	}
	if c, err := named(cachedApp.ID()); err != nil || c.AppID != cachedApp.ID() {
		t.Fatalf("got %v, %v", c, err)
	}
	if _, err := named(shop.ID()); !errors.Is(err, errRateLimited) {
		t.Fatalf("an app to look up: %v", err)
	}
}
