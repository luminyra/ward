package rpc

import (
	"context"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/application/user/command"
)

// EmailVerificationServer implements EmailVerificationService.
type EmailVerificationServer struct {
	userv1.UnimplementedEmailVerificationServiceServer
	users  userbus.CommandBus
	limits Limits
}

func NewEmailVerificationServer(users userbus.CommandBus, limits Limits) *EmailVerificationServer {
	return &EmailVerificationServer{users: users, limits: limits}
}

func (s *EmailVerificationServer) VerifyEmail(ctx context.Context, req *userv1.VerifyEmailRequest) (*userv1.VerifyEmailResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.users.VerifyEmail.Handle(ctx, command.VerifyEmailCommand{AppID: appID, Token: req.GetToken()}); err != nil {
		return nil, toPublic(err)
	}
	return &userv1.VerifyEmailResponse{}, nil
}

func (s *EmailVerificationServer) ResendVerificationEmail(ctx context.Context, req *userv1.ResendVerificationEmailRequest) (*userv1.ResendVerificationEmailResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := account(s.limits.Mail, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	if _, err := s.users.ResendVerificationEmail.Handle(ctx, command.ResendVerificationEmailCommand{
		AppID: appID, Email: req.GetEmail(),
	}); err != nil {
		return nil, toPublic(err)
	}
	return &userv1.ResendVerificationEmailResponse{}, nil
}
