// Package rpc implements ward's gRPC services. The same handlers serve
// native gRPC and the HTTP/JSON gateway.
package rpc

import (
	"context"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/application/user/command"
)

// RegistrationServer implements RegistrationService.
type RegistrationServer struct {
	userv1.UnimplementedRegistrationServiceServer
	users  userbus.CommandBus
	limits Limits
}

func NewRegistrationServer(users userbus.CommandBus, limits Limits) *RegistrationServer {
	return &RegistrationServer{users: users, limits: limits}
}

func (s *RegistrationServer) Register(ctx context.Context, req *userv1.RegisterRequest) (*userv1.RegisterResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := account(s.limits.Mail, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	if _, err := s.users.Register.Handle(ctx, command.RegisterCommand{
		AppID: appID, Email: req.GetEmail(), Password: req.GetPassword(), DisplayName: req.GetDisplayName(),
	}); err != nil {
		return nil, toPublic(err)
	}
	return &userv1.RegisterResponse{}, nil
}
