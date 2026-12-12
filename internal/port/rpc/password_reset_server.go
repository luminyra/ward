package rpc

import (
	"context"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/application/user/command"
)

// PasswordResetServer implements PasswordResetService.
type PasswordResetServer struct {
	userv1.UnimplementedPasswordResetServiceServer
	users  userbus.CommandBus
	limits Limits
}

func NewPasswordResetServer(users userbus.CommandBus, limits Limits) *PasswordResetServer {
	return &PasswordResetServer{users: users, limits: limits}
}

func (s *PasswordResetServer) RequestPasswordReset(ctx context.Context, req *userv1.RequestPasswordResetRequest) (*userv1.RequestPasswordResetResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := account(s.limits.Mail, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	if _, err := s.users.RequestPasswordReset.Handle(ctx, command.RequestPasswordResetCommand{
		AppID: appID, Email: req.GetEmail(),
	}); err != nil {
		return nil, toPublic(err)
	}
	return &userv1.RequestPasswordResetResponse{}, nil
}

func (s *PasswordResetServer) ResetPassword(ctx context.Context, req *userv1.ResetPasswordRequest) (*userv1.ResetPasswordResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.users.ResetPassword.Handle(ctx, command.ResetPasswordCommand{
		AppID: appID, Token: req.GetToken(), Password: req.GetPassword(),
	}); err != nil {
		return nil, toPublic(err)
	}
	return &userv1.ResetPasswordResponse{}, nil
}
