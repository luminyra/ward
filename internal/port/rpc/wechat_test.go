package rpc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/user"
)

var weChatIdentity = &identity.Identity{
	ID: uuid.NewV7(), Provider: "wechat", Issuer: app.WeChatIssuer, Subject: identity.WeChatSubject("", "", "union-ada"),
	OpenIDs: map[string]string{"wxmp": "open-ada"}, CreatedAt: time.Now(),
}

func (o operatorUsers) ImportIdentity(_ context.Context, appID, userID uuid.UUID, i accounts.ImportedIdentity) (*identity.Identity, error) {
	return weChatIdentity, o.record("ImportIdentity", appID, userID, i)
}

func (o operatorUsers) ListIdentities(_ context.Context, appID, userID uuid.UUID) ([]*identity.Identity, error) {
	return []*identity.Identity{weChatIdentity}, o.record("ListIdentities", appID, userID)
}

func TestAppServerSetsAWeChatProvider(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	set, err := s.SetIdentityProvider(t.Context(), &appv1.SetIdentityProviderRequest{
		AppId: shop.ID().String(),
		Provider: &appv1.IdentityProvider{Id: "wechat", Name: "WeChat", Kind: "wechat", Wechat: &appv1.WeChatApps{
			OpenAppId: "wxopen", MpAppId: "wxmp", MpScope: "snsapi_base", SignUp: true,
		}},
		WechatOpenSecret: "open-secret", WechatMpSecret: "mp-secret",
	})
	expect(t, used, "SetIdentityProvider", err)
	p, _ := used.args[1].(app.Provider)
	if p.WeChat.Open.Secret != "open-secret" || p.WeChat.MP.Secret != "mp-secret" || p.WeChat.MPScope != app.SNSAPIBase || !p.WeChat.SignUp {
		t.Fatalf("got %+v", p)
	}
	shown := set.GetIdentityProviders()[0]
	if shown.GetKind() != "wechat" || shown.GetIssuer() != app.WeChatIssuer || shown.GetWechat().GetOpenAppId() != "wxopen" ||
		shown.GetWechat().GetMpAppId() != "wxmp" || !shown.GetWechat().GetSignUp() {
		t.Fatalf("got %v", shown)
	}
	if text := set.String(); strings.Contains(text, "open-secret") || strings.Contains(text, "mp-secret") {
		t.Fatal("a secret was shown")
	}
}

func TestUserIdentities(t *testing.T) {
	used := &spy{}
	admin := NewUserAdminServer(operatorUsers{spy: used}, nil)
	appID, userID := shop.ID().String(), uuid.NewV7()
	imported, err := admin.ImportIdentity(t.Context(), &userv1.ImportIdentityRequest{AppId: appID, UserId: userID.String(),
		Identity: &userv1.ImportedIdentity{Provider: "wechat", UnionId: "union-ada", OpenIds: map[string]string{"wxmp": "open-ada"}}})
	expect(t, used, "ImportIdentity", err)
	if i, _ := used.args[2].(accounts.ImportedIdentity); i.UnionID != "union-ada" || i.OpenIDs["wxmp"] != "open-ada" {
		t.Fatalf("got %+v", used.args[2])
	}
	if imported.GetUnionId() != "union-ada" || imported.GetOpenIds()["wxmp"] != "open-ada" || imported.GetSubject() != "unionid:union-ada" {
		t.Fatalf("got %v", imported)
	}
	listed, err := admin.ListAppUserIdentities(t.Context(), &userv1.ListAppUserIdentitiesRequest{AppId: appID, UserId: userID.String()})
	expect(t, used, "ListIdentities", err)
	if len(listed.GetIdentities()) != 1 {
		t.Fatalf("got %v", listed)
	}
	if _, err := admin.ImportIdentity(t.Context(), &userv1.ImportIdentityRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := admin.ListAppUserIdentities(t.Context(), &userv1.ListAppUserIdentitiesRequest{AppId: appID, UserId: "nope"}); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}

	created, err := admin.CreateUser(t.Context(), &userv1.CreateUserRequest{AppId: appID, Username: "ada",
		Identities: []*userv1.ImportedIdentity{{Provider: "wechat", OpenIds: map[string]string{"wxmp": "open-ada"}}}})
	expect(t, used, "CreateUser", err)
	if n, _ := used.args[0].(accounts.NewUser); created == nil || len(n.Identities) != 1 || n.Identities[0].OpenIDs["wxmp"] != "open-ada" {
		t.Fatalf("got %+v", used.args[0])
	}

	// The backend reads them with its secret key.
	s := NewUserServer(used, operatorUsers{spy: used}, nil, nil)
	read, err := serve(t, bearer("sk_backend"), userv1.UserService_ListUserIdentities_FullMethodName, s.ListUserIdentities,
		&userv1.ListUserIdentitiesRequest{UserId: userID.String()})
	expect(t, used, "ListIdentities", err)
	if used.args[0] != backendApp.ID() || read.GetIdentities()[0].GetOpenIds()["wxmp"] != "open-ada" {
		t.Fatalf("got %v %v", used.args, read)
	}
	if _, err := serve(t, bearer("sk_backend"), userv1.UserService_ListUserIdentities_FullMethodName, s.ListUserIdentities,
		&userv1.ListUserIdentitiesRequest{UserId: "nope"}); !errors.Is(err, errUserNotFound) {
		t.Fatalf("got %v", err)
	}
	used.err = errors.New("database down")
	for name, call := range map[string]func() error{
		"import": func() error {
			_, err := admin.ImportIdentity(t.Context(), &userv1.ImportIdentityRequest{AppId: appID, UserId: userID.String()})
			return err
		},
		"list": func() error {
			_, err := admin.ListAppUserIdentities(t.Context(), &userv1.ListAppUserIdentitiesRequest{AppId: appID, UserId: userID.String()})
			return err
		},
		"read": func() error {
			_, err := serve(t, bearer("sk_backend"), userv1.UserService_ListUserIdentities_FullMethodName, s.ListUserIdentities,
				&userv1.ListUserIdentitiesRequest{UserId: userID.String()})
			return err
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s hid a failure", name)
		}
	}
	if _, err := s.ListUserIdentities(t.Context(), &userv1.ListUserIdentitiesRequest{UserId: userID.String()}); err == nil {
		t.Fatal("a call without an app was accepted")
	}
}
