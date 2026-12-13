package rpc

import (
	"context"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	appbus "github.com/luminyra/ward/internal/application/app"
	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/domain/app"
)

// AppServer implements AppService, the operator's management API. Malformed
// IDs are reported as unknown apps and keys.
type AppServer struct {
	appv1.UnimplementedAppServiceServer
	commands appbus.CommandBus
	queries  appbus.QueryBus
}

// NewAppServer serves AppService with the app commands and queries.
func NewAppServer(commands appbus.CommandBus, queries appbus.QueryBus) *AppServer {
	return &AppServer{commands: commands, queries: queries}
}

func (s *AppServer) CreateApp(ctx context.Context, req *appv1.CreateAppRequest) (*appv1.App, error) {
	a, err := s.commands.CreateApp.Handle(ctx, command.CreateAppCommand{Name: req.GetName()})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) ListApps(ctx context.Context, _ *appv1.ListAppsRequest) (*appv1.ListAppsResponse, error) {
	apps, err := s.queries.ListApps.Handle(ctx, query.ListAppsQuery{})
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListAppsResponse{Apps: make([]*appv1.App, len(apps))}
	for i, a := range apps {
		resp.Apps[i] = appToProto(a)
	}
	return resp, nil
}

func (s *AppServer) GetApp(ctx context.Context, req *appv1.GetAppRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.queries.GetApp.Handle(ctx, query.GetAppQuery{AppID: id})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetEmailLinks(ctx context.Context, req *appv1.SetEmailLinksRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.commands.SetEmailLinks.Handle(ctx, command.SetEmailLinksCommand{
		AppID: id, VerifyEmail: req.GetVerifyEmailUrl(), ResetPassword: req.GetResetPasswordUrl(),
	})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetAllowedOrigins(ctx context.Context, req *appv1.SetAllowedOriginsRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.commands.SetAllowedOrigins.Handle(ctx, command.SetAllowedOriginsCommand{AppID: id, Origins: req.GetAllowedOrigins()})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) CreateSecretKey(ctx context.Context, req *appv1.CreateSecretKeyRequest) (*appv1.CreateSecretKeyResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	created, err := s.commands.CreateSecretKey.Handle(ctx, command.CreateSecretKeyCommand{AppID: id})
	if err != nil {
		return nil, err
	}
	return &appv1.CreateSecretKeyResponse{SecretKey: secretKeyToProto(created.Key), Secret: created.Secret}, nil
}

func (s *AppServer) ListSecretKeys(ctx context.Context, req *appv1.ListSecretKeysRequest) (*appv1.ListSecretKeysResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	keys, err := s.queries.ListSecretKeys.Handle(ctx, query.ListSecretKeysQuery{AppID: id})
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListSecretKeysResponse{SecretKeys: make([]*appv1.SecretKey, len(keys))}
	for i, k := range keys {
		resp.SecretKeys[i] = secretKeyToProto(k)
	}
	return resp, nil
}

func (s *AppServer) RevokeSecretKey(ctx context.Context, req *appv1.RevokeSecretKeyRequest) (*appv1.SecretKey, error) {
	appID, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	keyID, err := app.ParseSecretKeyID(req.GetKeyId())
	if err != nil {
		return nil, err
	}
	k, err := s.commands.RevokeSecretKey.Handle(ctx, command.RevokeSecretKeyCommand{AppID: appID, KeyID: keyID})
	if err != nil {
		return nil, err
	}
	return secretKeyToProto(k), nil
}
