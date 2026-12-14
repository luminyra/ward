package rpc

import (
	"context"
	"uuid"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
)

// Accounts are the use cases of UserService; see accounts.Service.
type Accounts interface {
	Register(ctx context.Context, r accounts.Registration) error
	VerifyEmail(ctx context.Context, appID uuid.UUID, token string) error
	ResendVerificationEmail(ctx context.Context, appID uuid.UUID, email string) error
	RequestPasswordReset(ctx context.Context, appID uuid.UUID, email string) error
	ResetPassword(ctx context.Context, r accounts.PasswordReset) error
}

// UserServer implements UserService for the calling app's end users.
type UserServer struct {
	userv1.UnimplementedUserServiceServer
	accounts Accounts
}

// NewUserServer serves UserService with the account use cases.
func NewUserServer(accounts Accounts) *UserServer {
	return &UserServer{accounts: accounts}
}

func (s *UserServer) Register(ctx context.Context, req *userv1.RegisterRequest) (*userv1.RegisterResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.Register(ctx, accounts.Registration{
		AppID: appID, Email: req.GetEmail(), Password: req.GetPassword(), DisplayName: req.GetDisplayName(),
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
	if err := s.accounts.VerifyEmail(ctx, appID, req.GetToken()); err != nil {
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
