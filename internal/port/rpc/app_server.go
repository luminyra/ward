package rpc

import (
	"context"
	"time"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Apps are the operator's use cases; see apps.Manager.
type Apps interface {
	Create(ctx context.Context, n apps.NewApp) (*app.App, error)
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
	List(ctx context.Context) ([]*app.App, error)
	SetAllowedOrigins(ctx context.Context, id uuid.UUID, origins []string) (*app.App, error)
	SetEmailLinks(ctx context.Context, id uuid.UUID, links apps.EmailLinks) (*app.App, error)
	SetLoginPolicy(ctx context.Context, id uuid.UUID, p session.LoginPolicy) (*app.App, error)
	SetPasskeys(ctx context.Context, id uuid.UUID, rpID string, origins []string) (*app.App, error)
	SetRedirects(ctx context.Context, id uuid.UUID, r app.Redirects) (*app.App, error)
	SetIdentityProvider(ctx context.Context, id uuid.UUID, p app.Provider) (*app.App, error)
	RemoveIdentityProvider(ctx context.Context, id uuid.UUID, providerID string) (*app.App, error)
	SetPictureURL(ctx context.Context, id uuid.UUID, url string) (*app.App, error)
	Rename(ctx context.Context, id uuid.UUID, name string) (*app.App, error)
	SetIcon(ctx context.Context, id uuid.UUID, image []byte, by uuid.UUID) (*app.App, error)
	RemoveIcon(ctx context.Context, id, by uuid.UUID) (*app.App, error)
	History(ctx context.Context, id, before uuid.UUID, size int) ([]*app.Event, uuid.UUID, error)
	SetSignUp(ctx context.Context, id uuid.UUID, kinds []user.Kind, admission string) (*app.App, error)
	SetSignIn(ctx context.Context, id uuid.UUID, methods []app.Method) (*app.App, error)
	SetUsernamePolicy(ctx context.Context, id uuid.UUID, p user.UsernamePolicy) (*app.App, error)
	SetPasswordPolicy(ctx context.Context, id uuid.UUID, r apps.PasswordRules) (*app.App, error)
	SetAccountRates(ctx context.Context, id uuid.UUID, r app.AccountRates) (*app.App, error)
	SetSessionTimes(ctx context.Context, id uuid.UUID, t session.Times) (*app.App, error)
	SetCodePolicy(ctx context.Context, id uuid.UUID, p challenge.Policy) (*app.App, error)
	SetDeviceLoginLifetime(ctx context.Context, id uuid.UUID, d time.Duration) (*app.App, error)
	SetTextRate(ctx context.Context, id uuid.UUID, r app.Rate) (*app.App, error)
	SetDeviceLogin(ctx context.Context, id uuid.UUID, on bool) (*app.App, error)
	Delete(ctx context.Context, id uuid.UUID, confirmName string) error
	MailTemplates(ctx context.Context, appID uuid.UUID) ([]apps.MailTemplate, error)
	SetMailTemplate(ctx context.Context, appID uuid.UUID, t app.MailTemplate) (apps.MailTemplate, error)
	ResetMailTemplate(ctx context.Context, appID uuid.UUID, name string) (apps.MailTemplate, error)
	CreateSecretKey(ctx context.Context, appID uuid.UUID, readOnly bool, by uuid.UUID) (apps.CreatedSecretKey, error)
	ListSecretKeys(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error)
	RevokeSecretKey(ctx context.Context, appID, keyID, by uuid.UUID) (*app.SecretKey, error)
	CreateWebhook(ctx context.Context, appID uuid.UUID, spec app.WebhookSpec, enabled bool) (*app.Webhook, error)
	ListWebhooks(ctx context.Context, appID uuid.UUID) ([]*app.Webhook, error)
	GetWebhook(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, error)
	UpdateWebhook(ctx context.Context, appID, id uuid.UUID, change apps.WebhookChange) (*app.Webhook, error)
	RotateWebhookSecret(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, string, error)
	DeleteWebhook(ctx context.Context, appID, id uuid.UUID) error
}

// AppServer implements AppService, the operator's management API. Malformed
// IDs are reported as unknown apps and keys.
type AppServer struct {
	appv1.UnimplementedAppServiceServer
	apps    Apps
	iconURL func(*app.App) string
	// defaults hold where apps set nothing.
	defaults app.Defaults
}

// NewAppServer serves AppService with the operator's use cases. iconURL
// returns where an app's icon is, or an empty string for an app without one, and
// defaults are the deployment's, which apps are shown with.
func NewAppServer(apps Apps, iconURL func(*app.App) string, defaults app.Defaults) *AppServer {
	return &AppServer{apps: apps, iconURL: iconURL, defaults: defaults}
}

func (s *AppServer) toProto(a *app.App) *appv1.App {
	out := appToProto(a)
	out.IconUrl = s.iconURL(a)
	s.addPolicies(out, a)
	return out
}

func (s *AppServer) CreateApp(ctx context.Context, req *appv1.CreateAppRequest) (*appv1.App, error) {
	a, err := s.apps.Create(ctx, apps.NewApp{
		Name: req.GetName(), ShareUsersWith: req.GetShareUsersWith(), CloseSignUp: req.GetCloseSignUp(),
	})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) ListApps(ctx context.Context, _ *appv1.ListAppsRequest) (*appv1.ListAppsResponse, error) {
	all, err := s.apps.List(ctx)
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListAppsResponse{Apps: make([]*appv1.App, len(all))}
	for i, a := range all {
		resp.Apps[i] = s.toProto(a)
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
	return s.toProto(a), nil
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
	return s.toProto(a), nil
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
	a, err := s.apps.SetSignUp(ctx, id, kinds, req.GetAdmission())
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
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
	return s.toProto(a), nil
}

func (s *AppServer) SetUsernamePolicy(ctx context.Context, req *appv1.SetUsernamePolicyRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetUsernamePolicy(ctx, id, user.UsernamePolicy{
		ChangeInterval: req.GetChangeInterval().AsDuration(), Hold: req.GetHold().AsDuration(), Reserved: req.GetReserved(),
		GivenPrefix: req.GetGivenPrefix(),
	})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetDeviceLogin(ctx context.Context, req *appv1.SetDeviceLoginRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetDeviceLogin(ctx, id, req.GetEnabled())
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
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
	return s.toProto(a), nil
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
	return s.toProto(a), nil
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
	return s.toProto(a), nil
}

func (s *AppServer) SetIdentityProvider(ctx context.Context, req *appv1.SetIdentityProviderRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	given, wechat := req.GetProvider(), req.GetProvider().GetWechat()
	a, err := s.apps.SetIdentityProvider(ctx, id, app.Provider{
		ID: given.GetId(), Name: given.GetName(), Kind: given.GetKind(), Issuer: given.GetIssuer(),
		ClientID: given.GetClientId(), ClientSecret: req.GetClientSecret(),
		TeamID: req.GetTeamId(), KeyID: req.GetKeyId(), PrivateKey: req.GetPrivateKey(),
		WeChat: app.WeChatApps{
			Open:    app.WeChatApp{AppID: wechat.GetOpenAppId(), Secret: req.GetWechatOpenSecret()},
			MP:      app.WeChatApp{AppID: wechat.GetMpAppId(), Secret: req.GetWechatMpSecret()},
			MPScope: wechat.GetMpScope(), SignUp: wechat.GetSignUp(),
		},
		TakePicture: given.GetTakePicture(),
	})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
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
	return s.toProto(a), nil
}

func (s *AppServer) SetPictureURL(ctx context.Context, req *appv1.SetPictureURLRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetPictureURL(ctx, id, req.GetPictureUrl())
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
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
	return s.toProto(a), nil
}

func (s *AppServer) SetAppIcon(ctx context.Context, req *appv1.SetAppIconRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetIcon(ctx, id, req.GetImage(), callerOf(ctx).UserID)
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) RemoveAppIcon(ctx context.Context, req *appv1.RemoveAppIconRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.RemoveIcon(ctx, id, callerOf(ctx).UserID)
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) ListAppEvents(ctx context.Context, req *appv1.ListAppEventsRequest) (*appv1.ListAppEventsResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	before, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	events, next, err := s.apps.History(ctx, id, before, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListAppEventsResponse{Events: make([]*appv1.AppEvent, len(events)), NextPageToken: nextToken(next)}
	for i, e := range events {
		resp.Events[i] = &appv1.AppEvent{
			Type: string(e.Kind), Time: timestamppb.New(e.At), IpAddress: e.Client.IP, UserAgent: e.Client.UserAgent, KeyHint: e.KeyHint,
		}
		if e.UserID != (uuid.UUID{}) {
			resp.Events[i].UserId = e.UserID.String()
		}
	}
	return resp, nil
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
	return s.toProto(a), nil
}

func (s *AppServer) CreateSecretKey(ctx context.Context, req *appv1.CreateSecretKeyRequest) (*appv1.CreateSecretKeyResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	created, err := s.apps.CreateSecretKey(ctx, id, req.GetReadOnly(), callerOf(ctx).UserID)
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
	k, err := s.apps.RevokeSecretKey(ctx, appID, keyID, callerOf(ctx).UserID)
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

// webhookIDs reads the IDs of a request about one of an app's webhooks. A
// malformed webhook ID names no webhook.
func webhookIDs(appID, webhookID string) (uuid.UUID, uuid.UUID, error) {
	a, err := app.ParseID(appID)
	if err != nil {
		return uuid.UUID{}, uuid.UUID{}, err
	}
	w, err := uuid.Parse(webhookID)
	if err != nil {
		return uuid.UUID{}, uuid.UUID{}, app.ErrWebhookNotFound
	}
	return a, w, nil
}

func (s *AppServer) CreateWebhook(ctx context.Context, req *appv1.CreateWebhookRequest) (*appv1.CreateWebhookResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	w, err := s.apps.CreateWebhook(ctx, id, app.WebhookSpec{URL: req.GetUrl(), EventTypes: req.GetEventTypes(), Description: req.GetDescription()}, req.GetEnabled())
	if err != nil {
		return nil, err
	}
	return &appv1.CreateWebhookResponse{Webhook: webhookToProto(w), Secret: w.Secret()}, nil
}

func (s *AppServer) ListWebhooks(ctx context.Context, req *appv1.ListWebhooksRequest) (*appv1.ListWebhooksResponse, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	all, err := s.apps.ListWebhooks(ctx, id)
	if err != nil {
		return nil, err
	}
	resp := &appv1.ListWebhooksResponse{Webhooks: make([]*appv1.Webhook, len(all))}
	for i, w := range all {
		resp.Webhooks[i] = webhookToProto(w)
	}
	return resp, nil
}

func (s *AppServer) GetWebhook(ctx context.Context, req *appv1.GetWebhookRequest) (*appv1.Webhook, error) {
	appID, id, err := webhookIDs(req.GetAppId(), req.GetWebhookId())
	if err != nil {
		return nil, err
	}
	w, err := s.apps.GetWebhook(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	return webhookToProto(w), nil
}

func (s *AppServer) UpdateWebhook(ctx context.Context, req *appv1.UpdateWebhookRequest) (*appv1.Webhook, error) {
	appID, id, err := webhookIDs(req.GetAppId(), req.GetWebhookId())
	if err != nil {
		return nil, err
	}
	change := apps.WebhookChange{URL: req.Url, Description: req.Description, Enabled: req.Enabled}
	if req.EventTypes != nil {
		types := req.GetEventTypes().GetPatterns()
		change.EventTypes = &types
	}
	w, err := s.apps.UpdateWebhook(ctx, appID, id, change)
	if err != nil {
		return nil, err
	}
	return webhookToProto(w), nil
}

func (s *AppServer) RotateWebhookSecret(ctx context.Context, req *appv1.RotateWebhookSecretRequest) (*appv1.CreateWebhookResponse, error) {
	appID, id, err := webhookIDs(req.GetAppId(), req.GetWebhookId())
	if err != nil {
		return nil, err
	}
	w, secret, err := s.apps.RotateWebhookSecret(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	return &appv1.CreateWebhookResponse{Webhook: webhookToProto(w), Secret: secret}, nil
}

func (s *AppServer) DeleteWebhook(ctx context.Context, req *appv1.DeleteWebhookRequest) (*appv1.DeleteWebhookResponse, error) {
	appID, id, err := webhookIDs(req.GetAppId(), req.GetWebhookId())
	if err != nil {
		return nil, err
	}
	if err := s.apps.DeleteWebhook(ctx, appID, id); err != nil {
		return nil, err
	}
	return &appv1.DeleteWebhookResponse{}, nil
}
