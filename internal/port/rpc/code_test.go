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
	codeuse "github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

var sentCode = codeuse.Sent{ChallengeID: uuid.NewV7(), ExpiresAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

func (s *spy) SendCode(_ context.Context, appID uuid.UUID, identifier string) (codeuse.Sent, error) {
	return sentCode, s.record("SendCode", appID, identifier)
}

func (s *spy) SignInWithCode(_ context.Context, c sessions.CodeCredentials) (sessions.Tokens, error) {
	return s.tokens, s.record("SignInWithCode", c)
}

func (o ownAccount) ChangePhone(_ context.Context, who session.Identity, c accounts.PhoneChange) (codeuse.Sent, error) {
	return sentCode, o.record("ChangePhone", who, c)
}

func (o ownAccount) ConfirmPhoneChange(_ context.Context, who session.Identity, challengeID, code string) (*user.User, error) {
	return ada, o.record("ConfirmPhoneChange", who, challengeID, code)
}

func (r appsSpy) SetSignIn(_ context.Context, id uuid.UUID, methods []app.Method) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, shop.CreatedAt())
	if err := a.SetSignIn(methods); err != nil {
		return nil, err
	}
	return a, r.record("SetSignIn", id, methods)
}

func TestSessionServerSignsInByCode(t *testing.T) {
	used := &spy{tokens: sessions.Tokens{AccessToken: "access", RefreshToken: "refresh"}}
	s := NewSessionServer(used)

	sent, err := serve(t, shopBrowser(), sessionv1.SessionService_SendCode_FullMethodName, s.SendCode,
		&sessionv1.SendCodeRequest{Identifier: "+8613800138000"})
	expect(t, used, "SendCode", err)
	if sent.GetChallengeId() != sentCode.ChallengeID.String() || !sent.GetExpireTime().AsTime().Equal(sentCode.ExpiresAt) ||
		!slices.Equal(used.args, []any{shop.ID(), "+8613800138000"}) {
		t.Fatalf("got %v from %v", sent, used.args)
	}
	got, err := serve(t, shopBrowser(), sessionv1.SessionService_SignInWithCode_FullMethodName, s.SignInWithCode,
		&sessionv1.SignInWithCodeRequest{ChallengeId: "c", Code: "123456", Device: &sessionv1.Device{DeviceId: "d", Platform: "ios"}})
	expect(t, used, "SignInWithCode", err)
	want := sessions.CodeCredentials{AppID: shop.ID(), ChallengeID: "c", Code: "123456", Device: session.Device{ID: "d", Platform: session.IOS}}
	if got.GetAccessToken() != "access" || used.args[0] != want {
		t.Fatalf("got %v from %v", got, used.args)
	}

	used.err = challenge.ErrInvalidCode
	if _, err := s.SendCode(t.Context(), &sessionv1.SendCodeRequest{}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_SendCode_FullMethodName, s.SendCode, &sessionv1.SendCodeRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_SignInWithCode_FullMethodName, s.SignInWithCode, &sessionv1.SignInWithCodeRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.SignInWithCode(t.Context(), &sessionv1.SignInWithCodeRequest{}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
}

func TestAccountServerChangesThePhone(t *testing.T) {
	used := &spy{}
	own := ownAccount{spy: used}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	sent, err := serve(t, md, accountv1.AccountService_ChangePhone_FullMethodName, s.ChangePhone,
		&accountv1.ChangePhoneRequest{Phone: "+8613800138000", Password: "pw"})
	expect(t, used, "ChangePhone", err)
	if sent.GetChallengeId() != sentCode.ChallengeID.String() ||
		!slices.Equal(used.args, []any{signedInAs, accounts.PhoneChange{Phone: "+8613800138000", Password: "pw"}}) {
		t.Fatalf("got %v from %v", sent, used.args)
	}
	u, err := serve(t, md, accountv1.AccountService_ConfirmPhoneChange_FullMethodName, s.ConfirmPhoneChange,
		&accountv1.ConfirmPhoneChangeRequest{ChallengeId: "c", Code: "123456"})
	expect(t, used, "ConfirmPhoneChange", err)
	if u.GetUserId() != ada.ID().String() || !slices.Equal(used.args, []any{signedInAs, "c", "123456"}) {
		t.Fatalf("got %v from %v", u, used.args)
	}

	used.err = errors.New("database down")
	_, err = serve(t, md, accountv1.AccountService_ChangePhone_FullMethodName, s.ChangePhone, &accountv1.ChangePhoneRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	_, err = serve(t, md, accountv1.AccountService_ConfirmPhoneChange_FullMethodName, s.ConfirmPhoneChange, &accountv1.ConfirmPhoneChangeRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.ChangePhone(t.Context(), &accountv1.ChangePhoneRequest{}); err == nil {
		t.Fatal("a call without a user was accepted")
	}
	if _, err := s.ConfirmPhoneChange(t.Context(), &accountv1.ConfirmPhoneChangeRequest{}); err == nil {
		t.Fatal("a call without a user was accepted")
	}
}

func TestAppServerSetsSignIn(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	set, err := s.SetSignIn(t.Context(), &appv1.SetSignInRequest{AppId: shop.ID().String(), Methods: []string{"code", "password"}})
	expect(t, used, "SetSignIn", err)
	if !slices.Equal(set.GetSignIn(), []string{"code", "password"}) {
		t.Fatalf("got %v", set)
	}
	if _, err := s.SetSignIn(t.Context(), &appv1.SetSignInRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("a malformed app: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetSignIn(t.Context(), &appv1.SetSignInRequest{AppId: shop.ID().String(), Methods: []string{"code"}}); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

func TestCodeErrorsAreReported(t *testing.T) {
	for err, want := range map[error]error{
		challenge.ErrInvalidCode:  errCode,
		&session.DisabledError{}:  errDisabled,
		app.ErrMethodDisabled:     errMethodOff,
		codeuse.ErrNoTexts:        errNoTexts,
		session.ErrReauthenticate: errReauthenticate,
		factor.ErrInvalidCode:     errCode,
		factor.ErrNoPending:       errSignInExpired,
		factor.ErrUnavailable:     errNoTwoFactor,
		factor.ErrEnrolled:        errTwoFactorOn,
		factor.ErrNotEnrolled:     errTwoFactorOff,
		user.ErrPhoneUnverified:   errUnverifiedText,
	} {
		if got := toPublic(err); !errors.Is(got, want) {
			t.Errorf("%v is reported as %v", err, got)
		}
	}
}
