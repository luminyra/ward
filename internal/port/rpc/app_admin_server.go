package rpc

import (
	"context"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	appbus "github.com/luminyra/ward/internal/application/app"
	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/application/app/query"
)

// AppAdminServer implements AppAdminService.
type AppAdminServer struct {
	appv1.UnimplementedAppAdminServiceServer
	commands appbus.CommandBus
	queries  appbus.QueryBus
}

func NewAppAdminServer(commands appbus.CommandBus, queries appbus.QueryBus) *AppAdminServer {
	return &AppAdminServer{commands: commands, queries: queries}
}

func (s *AppAdminServer) CreateApp(ctx context.Context, req *appv1.CreateAppRequest) (*appv1.App, error) {
	a, err := s.commands.CreateApp.Handle(ctx, command.CreateAppCommand{Name: req.GetName()})
	if err != nil {
		return nil, toPublic(err)
	}
	return appToProto(a), nil
}

func (s *AppAdminServer) ListApps(ctx context.Context, _ *appv1.ListAppsRequest) (*appv1.ListAppsResponse, error) {
	apps, err := s.queries.ListApps.Handle(ctx, query.ListAppsQuery{})
	if err != nil {
		return nil, toPublic(err)
	}
	resp := &appv1.ListAppsResponse{Apps: make([]*appv1.App, len(apps))}
	for i, a := range apps {
		resp.Apps[i] = appToProto(a)
	}
	return resp, nil
}

func (s *AppAdminServer) GetApp(ctx context.Context, req *appv1.GetAppRequest) (*appv1.App, error) {
	a, err := s.queries.GetApp.Handle(ctx, query.GetAppQuery{AppID: req.GetAppId()})
	if err != nil {
		return nil, toPublic(err)
	}
	return appToProto(a), nil
}

func (s *AppAdminServer) SetEmailLinks(ctx context.Context, req *appv1.SetEmailLinksRequest) (*appv1.App, error) {
	a, err := s.commands.SetEmailLinks.Handle(ctx, command.SetEmailLinksCommand{
		AppID: req.GetAppId(), VerifyEmail: req.GetVerifyEmailUrl(), ResetPassword: req.GetResetPasswordUrl(),
	})
	if err != nil {
		return nil, toPublic(err)
	}
	return appToProto(a), nil
}

func (s *AppAdminServer) SetAllowedOrigins(ctx context.Context, req *appv1.SetAllowedOriginsRequest) (*appv1.App, error) {
	a, err := s.commands.SetAllowedOrigins.Handle(ctx, command.SetAllowedOriginsCommand{
		AppID: req.GetAppId(), Origins: req.GetAllowedOrigins(),
	})
	if err != nil {
		return nil, toPublic(err)
	}
	return appToProto(a), nil
}

func (s *AppAdminServer) CreateSecretKey(ctx context.Context, req *appv1.CreateSecretKeyRequest) (*appv1.CreateSecretKeyResponse, error) {
	created, err := s.commands.CreateSecretKey.Handle(ctx, command.CreateSecretKeyCommand{AppID: req.GetAppId()})
	if err != nil {
		return nil, toPublic(err)
	}
	return &appv1.CreateSecretKeyResponse{SecretKey: secretKeyToProto(created.Key), Secret: created.Secret}, nil
}

func (s *AppAdminServer) ListSecretKeys(ctx context.Context, req *appv1.ListSecretKeysRequest) (*appv1.ListSecretKeysResponse, error) {
	keys, err := s.queries.ListSecretKeys.Handle(ctx, query.ListSecretKeysQuery{AppID: req.GetAppId()})
	if err != nil {
		return nil, toPublic(err)
	}
	resp := &appv1.ListSecretKeysResponse{SecretKeys: make([]*appv1.SecretKey, len(keys))}
	for i, k := range keys {
		resp.SecretKeys[i] = secretKeyToProto(k)
	}
	return resp, nil
}

func (s *AppAdminServer) RevokeSecretKey(ctx context.Context, req *appv1.RevokeSecretKeyRequest) (*appv1.SecretKey, error) {
	k, err := s.commands.RevokeSecretKey.Handle(ctx, command.RevokeSecretKeyCommand{
		AppID: req.GetAppId(), KeyID: req.GetKeyId(),
	})
	if err != nil {
		return nil, toPublic(err)
	}
	return secretKeyToProto(k), nil
}
