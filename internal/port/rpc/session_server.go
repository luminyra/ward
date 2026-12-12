package rpc

import (
	"context"

	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	"github.com/luminyra/ward/internal/application/session/command"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// SessionServer implements SessionService.
type SessionServer struct {
	sessionv1.UnimplementedSessionServiceServer
	sessions sessionbus.CommandBus
	limits   Limits
}

func NewSessionServer(sessions sessionbus.CommandBus, limits Limits) *SessionServer {
	return &SessionServer{sessions: sessions, limits: limits}
}

func (s *SessionServer) Login(ctx context.Context, req *sessionv1.LoginRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := account(s.limits.Login, appID, req.GetEmail()); err != nil {
		return nil, err
	}
	t, err := s.sessions.Login.Handle(ctx, command.LoginCommand{AppID: appID, Email: req.GetEmail(), Password: req.GetPassword()})
	if err != nil {
		return nil, toPublic(err)
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) Refresh(ctx context.Context, req *sessionv1.RefreshRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.Refresh.Handle(ctx, command.RefreshCommand{AppID: appID, RefreshToken: req.GetRefreshToken()})
	if err != nil {
		return nil, toPublic(err)
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) Logout(ctx context.Context, req *sessionv1.LogoutRequest) (*sessionv1.LogoutResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.sessions.Logout.Handle(ctx, command.LogoutCommand{AppID: appID, RefreshToken: req.GetRefreshToken()}); err != nil {
		return nil, toPublic(err)
	}
	return &sessionv1.LogoutResponse{}, nil
}

func tokensToProto(t command.Tokens) *sessionv1.Tokens {
	return &sessionv1.Tokens{
		AccessToken:            t.AccessToken,
		AccessTokenExpireTime:  timestamppb.New(t.AccessTokenExpiresAt),
		RefreshToken:           t.RefreshToken,
		RefreshTokenExpireTime: timestamppb.New(t.RefreshTokenExpiresAt),
	}
}
