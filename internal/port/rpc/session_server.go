package rpc

import (
	"context"
	"uuid"

	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Sessions are the use cases of SessionService; see sessions.Service.
type Sessions interface {
	Login(ctx context.Context, c sessions.Credentials) (sessions.Tokens, error)
	SendCode(ctx context.Context, appID uuid.UUID, identifier string) (codes.Sent, error)
	SignInWithCode(ctx context.Context, c sessions.CodeCredentials) (sessions.Tokens, error)
	VerifyFactor(ctx context.Context, c sessions.FactorCredentials) (sessions.Tokens, error)
	BeginPasskey(ctx context.Context, appID uuid.UUID) (passkey.Request, error)
	SignInWithPasskey(ctx context.Context, c sessions.PasskeyCredentials) (sessions.Tokens, error)
	BeginDeviceLogin(ctx context.Context, appID uuid.UUID, method devicelogin.Method, device session.Device) (sessions.BegunDeviceLogin, error)
	DeviceLogin(ctx context.Context, appID uuid.UUID, secret string) (sessions.DeviceLoginStatus, error)
	SignInWithDevice(ctx context.Context, c sessions.DeviceCredentials) (sessions.Tokens, error)
	CancelDeviceLogin(ctx context.Context, appID uuid.UUID, secret string) error
	Refresh(ctx context.Context, appID uuid.UUID, refreshToken string, options ...sessions.RefreshOption) (sessions.Tokens, error)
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

func (s *SessionServer) SendCode(ctx context.Context, req *sessionv1.SendCodeRequest) (*sessionv1.SentCode, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	sent, err := s.sessions.SendCode(ctx, appID, req.GetIdentifier())
	if err != nil {
		return nil, err
	}
	return sentCodeToProto(sent), nil
}

func (s *SessionServer) SignInWithCode(ctx context.Context, req *sessionv1.SignInWithCodeRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.SignInWithCode(ctx, sessions.CodeCredentials{
		InviteCode: inviteCode(ctx, req.GetInviteCode()),
		AppID:      appID, ChallengeID: req.GetChallengeId(), Code: req.GetCode(), Device: deviceFromProto(req.GetDevice()),
	})
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) VerifyFactor(ctx context.Context, req *sessionv1.VerifyFactorRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.VerifyFactor(ctx, sessions.FactorCredentials{
		AppID: appID, ChallengeID: req.GetChallengeId(), Code: req.GetCode(),
	})
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) BeginPasskey(ctx context.Context, _ *sessionv1.BeginPasskeyRequest) (*sessionv1.PasskeyRequest, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.sessions.BeginPasskey(ctx, appID)
	if err != nil {
		return nil, err
	}
	return passkeyRequestToProto(r)
}

func (s *SessionServer) SignInWithPasskey(ctx context.Context, req *sessionv1.SignInWithPasskeyRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	credential, err := credentialJSON(req.GetCredential())
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.SignInWithPasskey(ctx, sessions.PasskeyCredentials{
		AppID: appID, ChallengeID: req.GetChallengeId(), Credential: credential, Device: deviceFromProto(req.GetDevice()),
	})
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) BeginDeviceLogin(ctx context.Context, req *sessionv1.BeginDeviceLoginRequest) (*sessionv1.BegunDeviceLogin, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	begun, err := s.sessions.BeginDeviceLogin(ctx, appID, devicelogin.Method(req.GetMethod()), deviceFromProto(req.GetDevice()))
	if err != nil {
		return nil, err
	}
	return &sessionv1.BegunDeviceLogin{Code: begun.Code, Secret: begun.Secret, ExpireTime: timestamppb.New(begun.ExpiresAt)}, nil
}

func (s *SessionServer) GetDeviceLogin(ctx context.Context, req *sessionv1.GetDeviceLoginRequest) (*sessionv1.DeviceLogin, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	status, err := s.sessions.DeviceLogin(ctx, appID, req.GetSecret())
	if err != nil {
		return nil, err
	}
	return &sessionv1.DeviceLogin{
		State: string(status.State), DisplayName: status.Name, Number: int32(status.Number), //nolint:gosec // Two digits.
		ExpireTime: timestamppb.New(status.ExpiresAt),
	}, nil
}

func (s *SessionServer) SignInWithDevice(ctx context.Context, req *sessionv1.SignInWithDeviceRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.sessions.SignInWithDevice(ctx, sessions.DeviceCredentials{
		AppID: appID, Secret: req.GetSecret(), Completion: req.GetCompletion(),
	})
	if err != nil {
		return nil, err
	}
	return tokensToProto(t), nil
}

func (s *SessionServer) CancelDeviceLogin(ctx context.Context, req *sessionv1.CancelDeviceLoginRequest) (*sessionv1.CancelDeviceLoginResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.CancelDeviceLogin(ctx, appID, req.GetSecret()); err != nil {
		return nil, err
	}
	return &sessionv1.CancelDeviceLoginResponse{}, nil
}

func (s *SessionServer) Refresh(ctx context.Context, req *sessionv1.RefreshRequest) (*sessionv1.Tokens, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	var options []sessions.RefreshOption
	if req.OrganizationId != nil {
		var id uuid.UUID
		if raw := req.GetOrganizationId(); raw != "" {
			if id, err = uuid.Parse(raw); err != nil {
				return nil, org.ErrNotMember
			}
		}
		options = append(options, sessions.InOrganization(id))
	}
	if callerOf(ctx).kind == backend {
		options = append(options, sessions.Authenticated())
	}
	t, err := s.sessions.Refresh(ctx, appID, req.GetRefreshToken(), options...)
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

func sentCodeToProto(s codes.Sent) *sessionv1.SentCode {
	return &sessionv1.SentCode{ChallengeId: s.ChallengeID.String(), ExpireTime: timestamppb.New(s.ExpiresAt)}
}

func passkeyRequestToProto(r passkey.Request) (*sessionv1.PasskeyRequest, error) {
	options, err := structpb.NewStruct(r.Options)
	if err != nil {
		return nil, err
	}
	return &sessionv1.PasskeyRequest{
		ChallengeId: r.ChallengeID.String(), Options: options, ExpireTime: timestamppb.New(r.ExpiresAt),
	}, nil
}

// credentialJSON is the device's answer as the use cases read it, empty when
// the request has none.
func credentialJSON(credential *structpb.Struct) ([]byte, error) {
	if credential == nil {
		return nil, nil
	}
	return credential.MarshalJSON()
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
	if f := t.SecondFactor; f != nil {
		methods := make([]string, len(f.Methods))
		for i, m := range f.Methods {
			methods[i] = string(m)
		}
		return &sessionv1.Tokens{SecondFactor: &sessionv1.SecondFactor{
			ChallengeId: f.ChallengeID.String(), Methods: methods, ExpireTime: timestamppb.New(f.ExpiresAt),
		}}
	}
	return &sessionv1.Tokens{
		AccessToken:            t.AccessToken,
		AccessTokenExpireTime:  timestamppb.New(t.AccessTokenExpiresAt),
		RefreshToken:           t.RefreshToken,
		RefreshTokenExpireTime: timestamppb.New(t.RefreshTokenExpiresAt),
	}
}
