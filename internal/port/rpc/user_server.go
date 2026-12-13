package rpc

import (
	"context"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/application/user/command"
)

// UserServer implements UserService for the calling app's end users.
type UserServer struct {
	userv1.UnimplementedUserServiceServer
	users userbus.CommandBus
}

// NewUserServer serves UserService with the user commands.
func NewUserServer(users userbus.CommandBus) *UserServer {
	return &UserServer{users: users}
}

func (s *UserServer) Register(ctx context.Context, req *userv1.RegisterRequest) (*userv1.RegisterResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.users.Register.Handle(ctx, command.RegisterCommand{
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
	if err := s.users.VerifyEmail.Handle(ctx, command.VerifyEmailCommand{AppID: appID, Token: req.GetToken()}); err != nil {
		return nil, err
	}
	return &userv1.VerifyEmailResponse{}, nil
}

func (s *UserServer) ResendVerificationEmail(ctx context.Context, req *userv1.ResendVerificationEmailRequest) (*userv1.ResendVerificationEmailResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.users.ResendVerificationEmail.Handle(ctx, command.ResendVerificationEmailCommand{
		AppID: appID, Email: req.GetEmail(),
	}); err != nil {
		return nil, err
	}
	return &userv1.ResendVerificationEmailResponse{}, nil
}

func (s *UserServer) RequestPasswordReset(ctx context.Context, req *userv1.RequestPasswordResetRequest) (*userv1.RequestPasswordResetResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.users.RequestPasswordReset.Handle(ctx, command.RequestPasswordResetCommand{
		AppID: appID, Email: req.GetEmail(),
	}); err != nil {
		return nil, err
	}
	return &userv1.RequestPasswordResetResponse{}, nil
}

func (s *UserServer) ResetPassword(ctx context.Context, req *userv1.ResetPasswordRequest) (*userv1.ResetPasswordResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.users.ResetPassword.Handle(ctx, command.ResetPasswordCommand{
		AppID: appID, Token: req.GetToken(), Password: req.GetPassword(),
	}); err != nil {
		return nil, err
	}
	return &userv1.ResetPasswordResponse{}, nil
}
