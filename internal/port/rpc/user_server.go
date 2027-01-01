package rpc

import (
	"context"
	"uuid"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Accounts are the use cases of UserService; see accounts.Service.
type Accounts interface {
	Rules(ctx context.Context, appID uuid.UUID) (accounts.Rules, error)
	Register(ctx context.Context, r accounts.Registration) error
	VerifyEmail(ctx context.Context, v accounts.EmailVerification) error
	ResendVerificationEmail(ctx context.Context, appID uuid.UUID, email string) error
	RequestPasswordReset(ctx context.Context, appID uuid.UUID, email string) error
	ResetPassword(ctx context.Context, r accounts.PasswordReset) error
	ConfirmEmailChange(ctx context.Context, l accounts.MailedLink) error
}

// Users are what a backend does with its app's users; see accounts.Operator.
type Users interface {
	Get(ctx context.Context, appID, userID uuid.UUID) (*user.User, error)
	Update(ctx context.Context, appID, userID uuid.UUID, change accounts.ProfileChange) (*user.User, error)
	ListIdentities(ctx context.Context, appID, userID uuid.UUID) ([]*identity.Identity, error)
}

// PushTargets are the use cases of the push tokens of an app's users; see
// sessions.Service.
type PushTargets interface {
	PushTargets(ctx context.Context, appID, userID uuid.UUID) ([]sessions.PushTarget, error)
	UnregisterPush(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string) error
}

// UserServer implements UserService for the calling app's end users and
// backend.
type UserServer struct {
	userv1.UnimplementedUserServiceServer
	accounts Accounts
	users    Users
	pushes   PushTargets
	reports  Reports
}

// Reports takes what an app's users report of one another; see
// reports.Service.
type Reports interface {
	Report(ctx context.Context, c reports.ReportUser) (reports.Reported, error)
}

// NewUserServer serves UserService with the account, push token and report
// use cases.
func NewUserServer(accounts Accounts, users Users, pushes PushTargets, reports Reports) *UserServer {
	return &UserServer{accounts: accounts, users: users, pushes: pushes, reports: reports}
}

// GetAccountRules answers anyone who names an app.
func (s *UserServer) GetAccountRules(ctx context.Context, _ *userv1.GetAccountRulesRequest) (*userv1.AccountRules, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := s.accounts.Rules(ctx, appID)
	if err != nil {
		return nil, err
	}
	out := &userv1.AccountRules{
		MinPasswordLength: int32(rules.Passwords.MinLength), MaxPasswordLength: user.MaxPasswordLength, //nolint:gosec // At most user.MostPasswordLength.
		Admission: rules.Admission,
	}
	for _, m := range rules.SignIn {
		out.SignIn = append(out.SignIn, string(m))
	}
	for _, k := range rules.SignUp {
		out.SignUp = append(out.SignUp, string(k))
	}
	return out, nil
}

func (s *UserServer) Register(ctx context.Context, req *userv1.RegisterRequest) (*userv1.RegisterResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.Register(ctx, accounts.Registration{
		InviteCode: inviteCode(ctx, req.GetInviteCode()),
		AppID:      appID, Email: req.GetEmail(), Username: req.GetUsername(), Password: req.GetPassword(),
		DisplayName: req.GetDisplayName(),
	}); err != nil {
		return nil, err
	}
	return &userv1.RegisterResponse{}, nil
}

func (s *UserServer) VerifyEmail(ctx context.Context, req *userv1.VerifyEmailRequest) (*userv1.VerifyEmailResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.VerifyEmail(ctx, accounts.EmailVerification{
		AppID: appID, Token: req.GetToken(), Password: req.GetPassword(),
		Discard: req.GetDiscardCredentials(),
	}); err != nil {
		return nil, err
	}
	return &userv1.VerifyEmailResponse{}, nil
}

func (s *UserServer) ResendVerificationEmail(ctx context.Context, req *userv1.ResendVerificationEmailRequest) (*userv1.ResendVerificationEmailResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.ResendVerificationEmail(ctx, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	return &userv1.ResendVerificationEmailResponse{}, nil
}

func (s *UserServer) RequestPasswordReset(ctx context.Context, req *userv1.RequestPasswordResetRequest) (*userv1.RequestPasswordResetResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.RequestPasswordReset(ctx, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	return &userv1.RequestPasswordResetResponse{}, nil
}

func (s *UserServer) ResetPassword(ctx context.Context, req *userv1.ResetPasswordRequest) (*userv1.ResetPasswordResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.ResetPassword(ctx, accounts.PasswordReset{
		AppID: appID, Token: req.GetToken(), Password: req.GetPassword(),
	}); err != nil {
		return nil, err
	}
	return &userv1.ResetPasswordResponse{}, nil
}

func (s *UserServer) ConfirmEmailChange(ctx context.Context, req *userv1.ConfirmEmailChangeRequest) (*userv1.ConfirmEmailChangeResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.ConfirmEmailChange(ctx, accounts.MailedLink{AppID: appID, Token: req.GetToken(), Password: req.GetPassword()}); err != nil {
		return nil, err
	}
	return &userv1.ConfirmEmailChangeResponse{}, nil
}

func (s *UserServer) GetUser(ctx context.Context, req *userv1.GetUserRequest) (*userv1.User, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	id, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	u, err := s.users.Get(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	return userToProto(u), nil
}

func (s *UserServer) UpdateUser(ctx context.Context, req *userv1.UpdateUserRequest) (*userv1.User, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	id, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	u, err := s.users.Update(ctx, appID, id, accounts.ProfileChange{DisplayName: req.DisplayName, Picture: req.Picture})
	if err != nil {
		return nil, err
	}
	return userToProto(u), nil
}

func (s *UserServer) ListUserIdentities(ctx context.Context, req *userv1.ListUserIdentitiesRequest) (*userv1.ListUserIdentitiesResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	id, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	all, err := s.users.ListIdentities(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	return userIdentitiesToProto(all), nil
}

func (s *UserServer) ListPushTargets(ctx context.Context, req *userv1.ListPushTargetsRequest) (*userv1.ListPushTargetsResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	id, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	targets, err := s.pushes.PushTargets(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	resp := &userv1.ListPushTargetsResponse{PushTargets: make([]*userv1.PushTarget, len(targets))}
	for i, t := range targets {
		resp.PushTargets[i] = &userv1.PushTarget{
			SessionId: t.Session.ID().String(), Device: deviceToProto(t.Session.Device()), Provider: string(t.Provider),
			Token: t.Token, Environment: string(t.Environment), UpdateTime: timestamppb.New(t.SetAt),
		}
		if onlyReads(ctx) {
			resp.PushTargets[i].SessionId = ""
		}
	}
	return resp, nil
}

func (s *UserServer) UnregisterPushToken(ctx context.Context, req *userv1.UnregisterPushTokenRequest) (*userv1.UnregisterPushTokenResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.pushes.UnregisterPush(ctx, appID, session.PushProvider(req.GetProvider()), req.GetToken()); err != nil {
		return nil, err
	}
	return &userv1.UnregisterPushTokenResponse{}, nil
}

func (s *UserServer) ReportUser(ctx context.Context, req *userv1.ReportUserRequest) (*userv1.ReportUserResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	id, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	reporter, err := user.ParseID(req.GetReporterId())
	if err != nil {
		return nil, err
	}
	r, err := s.reports.Report(ctx, reports.ReportUser{AppID: appID, UserID: id, ReporterID: reporter, Kind: req.GetKind(), Note: req.GetNote()})
	if err != nil {
		return nil, err
	}
	return &userv1.ReportUserResponse{CaseId: r.CaseID.String(), Duplicate: r.Duplicate}, nil
}

func userToProto(u *user.User) *userv1.User {
	out := &userv1.User{
		UserId:        u.ID().String(),
		Email:         u.Email().String(),
		EmailVerified: u.EmailVerified(),
		Username:      u.Username(),
		Phone:         u.Phone(),
		PhoneVerified: u.PhoneVerified(),
		DisplayName:   u.DisplayName(),
		Picture:       string(u.Picture()),
		CreateTime:    timestamppb.New(u.CreatedAt()),
		Disabled:      !u.CanSignIn(),
		DisableReason: u.Disabling().Reason,
	}
	if until := u.Disabling().Until; !until.IsZero() {
		out.DisableEndTime = timestamppb.New(until)
	}
	return out
}
