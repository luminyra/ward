package rpc

import (
	"context"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// Apps are the operator's use cases; see apps.Manager.
type Apps interface {
	Create(ctx context.Context, n apps.NewApp) (*app.App, error)
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
	List(ctx context.Context) ([]*app.App, error)
	SetAllowedOrigins(ctx context.Context, id uuid.UUID, origins []string) (*app.App, error)
	SetEmailLinks(ctx context.Context, id uuid.UUID, links apps.EmailLinks) (*app.App, error)
	SetWebhook(ctx context.Context, id uuid.UUID, url string) (*app.App, error)
	SetLoginPolicy(ctx context.Context, id uuid.UUID, p session.LoginPolicy) (*app.App, error)
	SetPasskeys(ctx context.Context, id uuid.UUID, rpID string, origins []string) (*app.App, error)
	SetRedirects(ctx context.Context, id uuid.UUID, r app.Redirects) (*app.App, error)
	SetIdentityProvider(ctx context.Context, id uuid.UUID, p app.Provider) (*app.App, error)
	RemoveIdentityProvider(ctx context.Context, id uuid.UUID, providerID string) (*app.App, error)
	Rename(ctx context.Context, id uuid.UUID, name string) (*app.App, error)
	SetSignUp(ctx context.Context, id uuid.UUID, kinds []user.Kind) (*app.App, error)
	SetSignIn(ctx context.Context, id uuid.UUID, methods []app.Method) (*app.App, error)
	Delete(ctx context.Context, id uuid.UUID, confirmName string) error
	MailTemplates(ctx context.Context, appID uuid.UUID) ([]apps.MailTemplate, error)
	SetMailTemplate(ctx context.Context, appID uuid.UUID, t app.MailTemplate) (apps.MailTemplate, error)
	ResetMailTemplate(ctx context.Context, appID uuid.UUID, name string) (apps.MailTemplate, error)
	CreateSecretKey(ctx context.Context, appID uuid.UUID) (apps.CreatedSecretKey, error)
	ListSecretKeys(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error)
	RevokeSecretKey(ctx context.Context, appID, keyID uuid.UUID) (*app.SecretKey, error)
}

// AppServer implements AppService, the operator's management API. Malformed
// IDs are reported as unknown apps and keys.
type AppServer struct {
	appv1.UnimplementedAppServiceServer
	apps Apps
}

// NewAppServer serves AppService with the operator's use cases.
func NewAppServer(apps Apps) *AppServer {
	return &AppServer{apps: apps}
}

func (s *AppServer) CreateApp(ctx context.Context, req *appv1.CreateAppRequest) (*appv1.App, error) {
	a, err := s.apps.Create(ctx, apps.NewApp{Name: req.GetName(), ShareUsersWith: req.GetShareUsersWith()})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) ListApps(ctx context.Context, _ *appv1.ListAppsRequest) (*appv1.ListAppsResponse, error) {
	all, err := s.apps.List(ctx)
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListAppsResponse{Apps: make([]*appv1.App, len(all))}
	for i, a := range all {
		resp.Apps[i] = appToProto(a)
	}
	return resp, nil
}

func (s *AppServer) GetApp(ctx context.Context, req *appv1.GetAppRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.Get(ctx, id)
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
	a, err := s.apps.SetEmailLinks(ctx, id, apps.EmailLinks{
		VerifyEmail:   req.GetVerifyEmailUrl(),
		ResetPassword: req.GetResetPasswordUrl(),
		ChangeEmail:   req.GetChangeEmailUrl(),
	})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetSignUp(ctx context.Context, req *appv1.SetSignUpRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	kinds := make([]user.Kind, len(req.GetIdentifiers()))
	for i, k := range req.GetIdentifiers() {
		kinds[i] = user.Kind(k)
	}
	a, err := s.apps.SetSignUp(ctx, id, kinds)
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetSignIn(ctx context.Context, req *appv1.SetSignInRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	methods := make([]app.Method, len(req.GetMethods()))
	for i, m := range req.GetMethods() {
		methods[i] = app.Method(m)
	}
	a, err := s.apps.SetSignIn(ctx, id, methods)
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetWebhook(ctx context.Context, req *appv1.SetWebhookRequest) (*appv1.SetWebhookResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetWebhook(ctx, id, req.GetUrl())
	if err != nil {
		return nil, err
	}
	return &appv1.SetWebhookResponse{App: appToProto(a), Secret: a.Webhook().Secret}, nil
}

func (s *AppServer) SetLoginPolicy(ctx context.Context, req *appv1.SetLoginPolicyRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	policy := session.LoginPolicy{MaxSessions: int(req.GetMaxSessions())}
	for _, r := range req.GetPlatformRules() {
		policy.Rules = append(policy.Rules, session.PlatformRule{
			Platform: session.Platform(r.GetPlatform()), Conflict: session.Conflict(r.GetConflict()),
		})
	}
	a, err := s.apps.SetLoginPolicy(ctx, id, policy)
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetPasskeys(ctx context.Context, req *appv1.SetPasskeysRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetPasskeys(ctx, id, req.GetRpId(), req.GetOrigins())
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetRedirectURIs(ctx context.Context, req *appv1.SetRedirectURIsRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetRedirects(ctx, id, app.Redirects{URIs: req.GetRedirectUris(), PostLogoutURIs: req.GetPostLogoutRedirectUris()})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) SetIdentityProvider(ctx context.Context, req *appv1.SetIdentityProviderRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetIdentityProvider(ctx, id, app.Provider{
		ID: req.GetProvider().GetId(), Name: req.GetProvider().GetName(), Issuer: req.GetProvider().GetIssuer(),
		ClientID: req.GetProvider().GetClientId(), ClientSecret: req.GetClientSecret(),
		TeamID: req.GetTeamId(), KeyID: req.GetKeyId(), PrivateKey: req.GetPrivateKey(),
	})
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) RemoveIdentityProvider(ctx context.Context, req *appv1.RemoveIdentityProviderRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.RemoveIdentityProvider(ctx, id, req.GetProviderId())
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) RenameApp(ctx context.Context, req *appv1.RenameAppRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.Rename(ctx, id, req.GetName())
	if err != nil {
		return nil, err
	}
	return appToProto(a), nil
}

func (s *AppServer) DeleteApp(ctx context.Context, req *appv1.DeleteAppRequest) (*appv1.DeleteAppResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	if err := s.apps.Delete(ctx, id, req.GetConfirmName()); err != nil {
		return nil, err
	}
	return &appv1.DeleteAppResponse{}, nil
}

func (s *AppServer) SetAllowedOrigins(ctx context.Context, req *appv1.SetAllowedOriginsRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetAllowedOrigins(ctx, id, req.GetAllowedOrigins())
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
	created, err := s.apps.CreateSecretKey(ctx, id)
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
	keys, err := s.apps.ListSecretKeys(ctx, id)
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
	k, err := s.apps.RevokeSecretKey(ctx, appID, keyID)
	if err != nil {
		return nil, err
	}
	return secretKeyToProto(k), nil
}

func (s *AppServer) ListMailTemplates(ctx context.Context, req *appv1.ListMailTemplatesRequest) (*appv1.ListMailTemplatesResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	all, err := s.apps.MailTemplates(ctx, id)
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListMailTemplatesResponse{Templates: make([]*appv1.MailTemplate, len(all))}
	for i, t := range all {
		resp.Templates[i] = mailTemplateToProto(t)
	}
	return resp, nil
}

func (s *AppServer) SetMailTemplate(ctx context.Context, req *appv1.SetMailTemplateRequest) (*appv1.MailTemplate, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	t, err := s.apps.SetMailTemplate(ctx, id, app.MailTemplate{Name: req.GetName(), Subject: req.GetSubject(), Text: req.GetText()})
	if err != nil {
		return nil, err
	}
	return mailTemplateToProto(t), nil
}

func (s *AppServer) ResetMailTemplate(ctx context.Context, req *appv1.ResetMailTemplateRequest) (*appv1.MailTemplate, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	t, err := s.apps.ResetMailTemplate(ctx, id, req.GetName())
	if err != nil {
		return nil, err
	}
	return mailTemplateToProto(t), nil
}

func mailTemplateToProto(t apps.MailTemplate) *appv1.MailTemplate {
	return &appv1.MailTemplate{Name: t.Name, Subject: t.Subject, Text: t.Text, Custom: t.Custom}
}
