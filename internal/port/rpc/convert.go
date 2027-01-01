package rpc

import (
	"cmp"
	"encoding/base64"
	"time"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func appToProto(a *app.App) *appv1.App {
	origins := a.AllowedOrigins()
	allowed := make([]string, len(origins))
	for i, o := range origins {
		allowed[i] = string(o)
	}
	signUp := make([]string, len(a.SignUp()))
	for i, k := range a.SignUp() {
		signUp[i] = string(k)
	}
	signIn := make([]string, len(a.SignIn()))
	for i, m := range a.SignIn() {
		signIn[i] = string(m)
	}
	links, policy, usernames := a.EmailLinks(), a.LoginPolicy(), a.UsernamePolicy()
	rules := make([]*appv1.PlatformRule, len(policy.Rules))
	for i, r := range policy.Rules {
		rules[i] = &appv1.PlatformRule{Platform: string(r.Platform), Conflict: string(r.Conflict)}
	}
	return &appv1.App{
		AppId: a.ID().String(), PoolId: a.PoolID().String(), SignUp: signUp, Admission: a.Admission(), SignIn: signIn, Name: a.Name(), AllowedOrigins: allowed, CreateTime: timestamppb.New(a.CreatedAt()),
		VerifyEmailUrl: string(links.VerifyEmail), ResetPasswordUrl: string(links.ResetPassword),
		ChangeEmailUrl: string(links.ChangeEmail),
		PasskeyRpId:    a.Passkeys().RPID, PasskeyOrigins: a.Passkeys().Origins,
		IdentityProviders: providersToProto(a.Providers()),
		RedirectUris:      a.Redirects().URIs, PostLogoutRedirectUris: a.Redirects().PostLogoutURIs,
		PictureUrl:  string(a.PictureURL()),
		LoginPolicy: &appv1.LoginPolicy{PlatformRules: rules, MaxSessions: int32(policy.MaxSessions)}, //nolint:gosec // At most session.MaxSessionsLimit.
		UsernamePolicy: &appv1.UsernamePolicy{
			ChangeInterval: durationpb.New(usernames.ChangeInterval), Hold: durationpb.New(usernames.Hold), Reserved: usernames.Reserved,
			GivenPrefix: usernames.GivenPrefix,
		},
		DeviceLogin: a.DeviceLogin(),
	}
}

// providersToProto leaves the secrets out.
func providersToProto(all []app.Provider) []*appv1.IdentityProvider {
	out := make([]*appv1.IdentityProvider, len(all))
	for i, p := range all {
		out[i] = &appv1.IdentityProvider{Id: p.ID, Name: p.Name, Kind: cmp.Or(p.Kind, app.OpenIDConnect), Issuer: p.Issuer, ClientId: p.ClientID, TakePicture: p.TakePicture}
		if p.IsWeChat() {
			out[i].Wechat = &appv1.WeChatApps{
				OpenAppId: p.WeChat.Open.AppID, MpAppId: p.WeChat.MP.AppID, MpScope: p.WeChat.MPScope, SignUp: p.WeChat.SignUp,
			}
		}
	}
	return out
}

func passkeyToProto(p *passkey.Passkey) *accountv1.Passkey {
	return &accountv1.Passkey{
		PasskeyId: p.ID().String(), Name: p.Name(), CreateTime: timestamppb.New(p.CreatedAt()),
		LastUsedTime: optionalTime(p.LastUsedAt()), RpId: p.RPID(),
		CredentialId: base64.RawURLEncoding.EncodeToString(p.CredentialID()),
	}
}

func webhookToProto(w *app.Webhook) *appv1.Webhook {
	out := &appv1.Webhook{
		WebhookId: w.ID().String(), AppId: w.AppID().String(), Url: w.URL(), EventTypes: w.EventTypes(), Description: w.Description(),
		Enabled: w.Enabled(), CreateTime: timestamppb.New(w.CreatedAt()), UpdateTime: timestamppb.New(w.UpdatedAt()),
	}
	if previous, until := w.PreviousSecret(); previous != "" {
		out.PreviousSecretExpireTime = timestamppb.New(until)
	}
	return out
}

func secretKeyToProto(k *app.SecretKey) *appv1.SecretKey {
	return &appv1.SecretKey{
		KeyId: k.ID().String(), Hint: k.Hint(), CreateTime: timestamppb.New(k.CreatedAt()), RevokeTime: optionalTime(k.RevokedAt()),
		ReadOnly: k.ReadOnly(),
	}
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func eventsToProto(events []*activity.Event) []*userv1.SecurityEvent {
	out := make([]*userv1.SecurityEvent, len(events))
	for i, e := range events {
		out[i] = &userv1.SecurityEvent{
			Type: string(e.Kind), Time: timestamppb.New(e.At), IpAddress: e.Client.IP, UserAgent: e.Client.UserAgent,
		}
	}
	return out
}
