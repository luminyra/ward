package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/protobuf/types/known/structpb"
)

// aPasskey is one the spies answer with, last used at the minute.
func aPasskey() *passkey.Passkey {
	used := time.Unix(60, 0)
	return passkey.Restore(uuid.MustParse("01890000-0000-7000-8000-000000000001"), ada.ID(), "example.com",
		[]byte("credential"), []byte("key"), 0, "phone", time.Unix(30, 0), &used)
}

var aPasskeyRequest = passkey.Request{
	ChallengeID: uuid.MustParse("01890000-0000-7000-8000-000000000002"),
	Options:     map[string]any{"rpId": "example.com", "timeout": int64(1000), "allowCredentials": []any{}},
	ExpiresAt:   time.Unix(90, 0),
}

func (s *spy) BeginPasskey(_ context.Context, appID uuid.UUID) (passkey.Request, error) {
	return aPasskeyRequest, s.record("BeginPasskey", appID)
}

func (s *spy) SignInWithPasskey(_ context.Context, c sessions.PasskeyCredentials) (sessions.Tokens, error) {
	return s.tokens, s.record("SignInWithPasskey", c)
}

func (o ownAccount) ListPasskeys(_ context.Context, who session.Identity) ([]*passkey.Passkey, error) {
	return []*passkey.Passkey{aPasskey()}, o.record("ListPasskeys", who)
}

func (o ownAccount) BeginPasskey(_ context.Context, who session.Identity, password string) (passkey.Request, error) {
	return aPasskeyRequest, o.record("BeginPasskeyRegistration", who, password)
}

func (o ownAccount) CreatePasskey(_ context.Context, who session.Identity, n accounts.NewPasskey) (*passkey.Passkey, error) {
	return aPasskey(), o.record("CreatePasskey", who, n)
}

func (o ownAccount) DeletePasskey(_ context.Context, who session.Identity, passkeyID, password string) error {
	return o.record("DeletePasskey", who, passkeyID, password)
}

func (r appsSpy) SetPasskeys(_ context.Context, id uuid.UUID, rpID string, origins []string) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, app.Webhook{}, time.Now())
	if err := a.SetPasskeys(rpID, origins); err != nil {
		return nil, err
	}
	return a, r.record("SetPasskeys", id, rpID, origins)
}

func (r appsSpy) SetRedirects(_ context.Context, id uuid.UUID, redirects app.Redirects) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, app.Webhook{}, time.Now())
	if err := a.SetRedirects(redirects); err != nil {
		return nil, err
	}
	return a, r.record("SetRedirects", id, redirects)
}

func TestSessionServerSignsInWithPasskeys(t *testing.T) {
	used := &spy{tokens: sessions.Tokens{AccessToken: "access"}}
	s := NewSessionServer(used)

	begun, err := serve(t, shopBrowser(), sessionv1.SessionService_BeginPasskey_FullMethodName, s.BeginPasskey,
		&sessionv1.BeginPasskeyRequest{})
	expect(t, used, "BeginPasskey", err)
	if begun.GetChallengeId() != aPasskeyRequest.ChallengeID.String() || begun.GetExpireTime().GetSeconds() != 90 ||
		begun.GetOptions().GetFields()["rpId"].GetStringValue() != "example.com" {
		t.Fatalf("got %v", begun)
	}

	credential, err := structpb.NewStruct(map[string]any{"id": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := serve(t, shopBrowser(), sessionv1.SessionService_SignInWithPasskey_FullMethodName, s.SignInWithPasskey,
		&sessionv1.SignInWithPasskeyRequest{ChallengeId: "c", Credential: credential, Device: &sessionv1.Device{Platform: "ios"}})
	expect(t, used, "SignInWithPasskey", err)
	c, _ := used.args[0].(sessions.PasskeyCredentials)
	if got.GetAccessToken() != "access" || c.AppID != shop.ID() || c.ChallengeID != "c" || string(c.Credential) != `{"id":"abc"}` ||
		c.Device.Platform != session.IOS {
		t.Fatalf("got %v from %+v", got, c)
	}
	// Without a credential the use case is handed none, which it refuses.
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_SignInWithPasskey_FullMethodName, s.SignInWithPasskey,
		&sessionv1.SignInWithPasskeyRequest{})
	expect(t, used, "SignInWithPasskey", err)
	if c, _ := used.args[0].(sessions.PasskeyCredentials); len(c.Credential) != 0 {
		t.Fatalf("got %q", c.Credential)
	}

	used.err = errors.New("database down")
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_SignInWithPasskey_FullMethodName, s.SignInWithPasskey,
		&sessionv1.SignInWithPasskeyRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := serve(t, shopBrowser(), sessionv1.SessionService_BeginPasskey_FullMethodName, s.BeginPasskey,
		&sessionv1.BeginPasskeyRequest{}); err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.BeginPasskey(t.Context(), &sessionv1.BeginPasskeyRequest{}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
	if _, err := s.SignInWithPasskey(t.Context(), &sessionv1.SignInWithPasskeyRequest{}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
}

func TestAccountServerManagesPasskeys(t *testing.T) {
	used := &spy{}
	own := ownAccount{spy: used}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	listed, err := serve(t, md, accountv1.AccountService_ListPasskeys_FullMethodName, s.ListPasskeys, &accountv1.ListPasskeysRequest{})
	expect(t, used, "ListPasskeys", err)
	if p := listed.GetPasskeys(); len(p) != 1 || p[0].GetPasskeyId() != aPasskey().ID().String() || p[0].GetName() != "phone" ||
		p[0].GetCreateTime().GetSeconds() != 30 || p[0].GetLastUsedTime().GetSeconds() != 60 || p[0].GetRpId() != "example.com" ||
		p[0].GetCredentialId() != "Y3JlZGVudGlhbA" {
		t.Fatalf("got %v", listed)
	}
	begun, err := serve(t, md, accountv1.AccountService_BeginPasskeyRegistration_FullMethodName, s.BeginPasskeyRegistration,
		&accountv1.BeginPasskeyRegistrationRequest{Password: "pw"})
	expect(t, used, "BeginPasskeyRegistration", err)
	if begun.GetChallengeId() == "" || !slices.Equal(used.args, []any{signedInAs, "pw"}) {
		t.Fatalf("got %v from %v", begun, used.args)
	}
	credential, err := structpb.NewStruct(map[string]any{"id": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	made, err := serve(t, md, accountv1.AccountService_CreatePasskey_FullMethodName, s.CreatePasskey,
		&accountv1.CreatePasskeyRequest{ChallengeId: "c", Credential: credential, Name: "phone"})
	expect(t, used, "CreatePasskey", err)
	n, _ := used.args[1].(accounts.NewPasskey)
	if made.GetName() != "phone" || n.ChallengeID != "c" || string(n.Credential) != `{"id":"abc"}` || n.Name != "phone" {
		t.Fatalf("got %v from %+v", made, n)
	}
	_, err = serve(t, md, accountv1.AccountService_DeletePasskey_FullMethodName, s.DeletePasskey,
		&accountv1.DeletePasskeyRequest{PasskeyId: "p", Password: "pw"})
	expect(t, used, "DeletePasskey", err)
	if !slices.Equal(used.args, []any{signedInAs, "p", "pw"}) {
		t.Fatalf("got %v", used.args)
	}

	used.err = errors.New("database down")
	fails(t, md, accountv1.AccountService_ListPasskeys_FullMethodName, s.ListPasskeys, &accountv1.ListPasskeysRequest{})
	fails(t, md, accountv1.AccountService_BeginPasskeyRegistration_FullMethodName, s.BeginPasskeyRegistration,
		&accountv1.BeginPasskeyRegistrationRequest{})
	fails(t, md, accountv1.AccountService_CreatePasskey_FullMethodName, s.CreatePasskey, &accountv1.CreatePasskeyRequest{})
	fails(t, md, accountv1.AccountService_DeletePasskey_FullMethodName, s.DeletePasskey, &accountv1.DeletePasskeyRequest{})
}

func TestAppServerSetsPasskeys(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used})
	set, err := s.SetPasskeys(t.Context(), &appv1.SetPasskeysRequest{
		AppId: shop.ID().String(), RpId: "example.com", Origins: []string{"https://shop.example.com"},
	})
	expect(t, used, "SetPasskeys", err)
	if set.GetPasskeyRpId() != "example.com" || !slices.Equal(set.GetPasskeyOrigins(), []string{"https://shop.example.com"}) {
		t.Fatalf("got %v", set)
	}
	if _, err := s.SetPasskeys(t.Context(), &appv1.SetPasskeysRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetPasskeys(t.Context(), &appv1.SetPasskeysRequest{AppId: shop.ID().String()}); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

func TestPasskeyErrors(t *testing.T) {
	for failure, want := range map[error]error{
		passkey.ErrInvalid: errPasskey, passkey.ErrNoChallenge: errPasskey, passkey.ErrNotFound: errNoPasskey,
		passkey.ErrExists: errPasskeyExists, passkey.ErrTooMany: errTooManyKeys,
	} {
		if got := toPublic(failure); !errors.Is(got, want) {
			t.Errorf("%v: got %v", failure, got)
		}
	}
}
