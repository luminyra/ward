package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/factor"
	"google.golang.org/grpc/metadata"
)

func (s *spy) VerifyFactor(_ context.Context, c sessions.FactorCredentials) (sessions.Tokens, error) {
	return s.tokens, s.record("VerifyFactor", c)
}

func TestSessionServerAsksForASecondFactor(t *testing.T) {
	waiting := &sessions.SecondFactor{
		ChallengeID: uuid.NewV7(), Methods: []factor.Method{factor.AuthenticatorMethod, factor.RecoveryMethod}, ExpiresAt: time.Unix(60, 0),
	}
	used := &spy{tokens: sessions.Tokens{SecondFactor: waiting}}
	s := NewSessionServer(used)

	got, err := serve(t, shopBrowser(), sessionv1.SessionService_Login_FullMethodName, s.Login, &sessionv1.LoginRequest{})
	expect(t, used, "Login", err)
	f := got.GetSecondFactor()
	if f.GetChallengeId() != waiting.ChallengeID.String() || !slices.Equal(f.GetMethods(), []string{"totp", "recovery_code"}) ||
		f.GetExpireTime().GetSeconds() != 60 {
		t.Fatalf("got %v", got)
	}
	// Nothing else is set, not even times of zero.
	if got.GetAccessToken() != "" || got.GetAccessTokenExpireTime() != nil || got.GetRefreshTokenExpireTime() != nil {
		t.Fatalf("got %v", got)
	}

	used.tokens = sessions.Tokens{AccessToken: "access"}
	got, err = serve(t, shopBrowser(), sessionv1.SessionService_VerifyFactor_FullMethodName, s.VerifyFactor,
		&sessionv1.VerifyFactorRequest{ChallengeId: "c", Code: "123456"})
	expect(t, used, "VerifyFactor", err)
	want := sessions.FactorCredentials{AppID: shop.ID(), ChallengeID: "c", Code: "123456"}
	if got.GetAccessToken() != "access" || got.GetSecondFactor() != nil || used.args[0] != want {
		t.Fatalf("got %v from %v", got, used.args)
	}
	used.err = factor.ErrInvalidCode
	_, err = serve(t, shopBrowser(), sessionv1.SessionService_VerifyFactor_FullMethodName, s.VerifyFactor, &sessionv1.VerifyFactorRequest{})
	if err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.VerifyFactor(t.Context(), &sessionv1.VerifyFactorRequest{}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
}

func TestAccountServerManagesFactors(t *testing.T) {
	used := &spy{}
	own := ownAccount{spy: used}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	status, err := serve(t, md, accountv1.AccountService_GetFactors_FullMethodName, s.GetFactors, &accountv1.GetFactorsRequest{})
	expect(t, used, "FactorStatus", err)
	if !status.GetTotp() || status.GetRecoveryCodesLeft() != 9 {
		t.Fatalf("got %v", status)
	}
	enrolled, err := serve(t, md, accountv1.AccountService_EnrollTotp_FullMethodName, s.EnrollTotp, &accountv1.EnrollTotpRequest{Password: "pw"})
	expect(t, used, "EnrollTOTP", err)
	if enrolled.GetSecret() != "SECRET" || enrolled.GetUri() != "otpauth://totp/x" || !slices.Equal(used.args, []any{signedInAs, "pw"}) {
		t.Fatalf("got %v from %v", enrolled, used.args)
	}
	confirmed, err := serve(t, md, accountv1.AccountService_ConfirmTotp_FullMethodName, s.ConfirmTotp, &accountv1.ConfirmTotpRequest{Code: "123456"})
	expect(t, used, "ConfirmTOTP", err)
	if !slices.Equal(confirmed.GetCodes(), []string{"aaaaa-bbbbb"}) || !slices.Equal(used.args, []any{signedInAs, "123456"}) {
		t.Fatalf("got %v from %v", confirmed, used.args)
	}
	replaced, err := serve(t, md, accountv1.AccountService_RegenerateRecoveryCodes_FullMethodName, s.RegenerateRecoveryCodes,
		&accountv1.RegenerateRecoveryCodesRequest{Password: "pw"})
	expect(t, used, "RegenerateRecoveryCodes", err)
	if !slices.Equal(replaced.GetCodes(), []string{"ccccc-ddddd"}) {
		t.Fatalf("got %v", replaced)
	}
	_, err = serve(t, md, accountv1.AccountService_DisableTotp_FullMethodName, s.DisableTotp, &accountv1.DisableTotpRequest{Password: "pw"})
	expect(t, used, "DisableTOTP", err)

	admin := NewUserAdminServer(operatorUsers{spy: used}, nil)
	u, err := admin.ResetFactors(t.Context(), &userv1.ResetFactorsRequest{AppId: shop.ID().String(), UserId: ada.ID().String()})
	expect(t, used, "ResetFactors", err)
	if u.GetUserId() != ada.ID().String() {
		t.Fatalf("got %v", u)
	}

	used.err = errors.New("database down")
	fails(t, md, accountv1.AccountService_GetFactors_FullMethodName, s.GetFactors, &accountv1.GetFactorsRequest{})
	fails(t, md, accountv1.AccountService_EnrollTotp_FullMethodName, s.EnrollTotp, &accountv1.EnrollTotpRequest{})
	fails(t, md, accountv1.AccountService_ConfirmTotp_FullMethodName, s.ConfirmTotp, &accountv1.ConfirmTotpRequest{})
	fails(t, md, accountv1.AccountService_DisableTotp_FullMethodName, s.DisableTotp, &accountv1.DisableTotpRequest{})
	fails(t, md, accountv1.AccountService_RegenerateRecoveryCodes_FullMethodName, s.RegenerateRecoveryCodes,
		&accountv1.RegenerateRecoveryCodesRequest{})
}

// fails checks that method passes on its use case's failure, and takes no
// call without a signed-in user.
func fails[Req, Resp any](t *testing.T, md metadata.MD, method string, handle func(context.Context, Req) (Resp, error), req Req) {
	t.Helper()
	if _, err := serve(t, md, method, handle, req); err == nil {
		t.Errorf("%s: a failure was hidden", method)
	}
	if _, err := handle(t.Context(), req); !errors.Is(err, errCredentials) {
		t.Errorf("%s anonymously: %v", method, err)
	}
}
