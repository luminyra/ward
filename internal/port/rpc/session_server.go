package rpc

import (
	"context"
	"uuid"

	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Sessions are the use cases of SessionService; see sessions.Service.
type Sessions interface {
	Login(ctx context.Context, c sessions.Credentials) (sessions.Tokens, error)
	Refresh(ctx context.Context, appID uuid.UUID, refreshToken string) (sessions.Tokens, error)
	Logout(ctx context.Context, appID uuid.UUID, refreshToken string) error
}

// SessionServer implements SessionService for the calling app's end users.
type SessionServer struct {
	sessionv1.UnimplementedSessionServiceServer
	sessions Sessions
}

// NewSessionServer serves SessionService with the session use cases.
func NewSessionServer(sessions Sessions) *SessionServer {
	return &SessionServer{sessions: sessions}
}

func (s *SessionServer) Login(ctx context.Context, req *sessionv1.LoginRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.Login(ctx, sessions.Credentials{
		AppID: appID, Identifier: req.GetIdentifier(), Password: req.GetPassword(), Device: deviceFromProto(req.GetDevice()),
	})
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) Refresh(ctx context.Context, req *sessionv1.RefreshRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.Refresh(ctx, appID, req.GetRefreshToken())
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) Logout(ctx context.Context, req *sessionv1.LogoutRequest) (*sessionv1.LogoutResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.Logout(ctx, appID, req.GetRefreshToken()); err != nil {
		return nil, err
	}
	return &sessionv1.LogoutResponse{}, nil
}

func deviceFromProto(d *sessionv1.Device) session.Device {
	return session.Device{
		ID: d.GetDeviceId(), Platform: session.Platform(d.GetPlatform()), Name: d.GetName(), Model: d.GetModel(),
		AppVersion: d.GetAppVersion(),
	}
}

func deviceToProto(d session.Device) *sessionv1.Device {
	return &sessionv1.Device{
		DeviceId: d.ID, Platform: string(d.Platform), Name: d.Name, Model: d.Model, AppVersion: d.AppVersion,
	}
}

func tokensToProto(t sessions.Tokens) *sessionv1.Tokens {
	return &sessionv1.Tokens{
		AccessToken:            t.AccessToken,
		AccessTokenExpireTime:  timestamppb.New(t.AccessTokenExpiresAt),
		RefreshToken:           t.RefreshToken,
		RefreshTokenExpireTime: timestamppb.New(t.RefreshTokenExpiresAt),
	}
}
