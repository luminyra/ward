//go:build integration

package persistence_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestWeChatIdentities(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	apps := persistence.NewAppRepository(db)
	shop := newApp(t, db)
	wechat := app.Provider{ID: "wechat", Name: "WeChat", Kind: app.WeChat, WeChat: app.WeChatApps{
		Open: app.WeChatApp{AppID: "wxopen", Secret: "open-secret"}, MP: app.WeChatApp{AppID: "wxmp", Secret: "mp-secret"},
		MPScope: app.SNSAPIBase, SignUp: true,
	}}
	if err := apps.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetProvider(wechat) }); err != nil {
		t.Fatal(err)
	}
	read, err := apps.Get(ctx, shop.ID())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := read.Provider("wechat"); got.Kind != app.WeChat || got.Issuer != app.WeChatIssuer || got.WeChat != (app.WeChatApps{
		Open: wechat.WeChat.Open, MP: wechat.WeChat.MP, MPScope: app.SNSAPIBase, SignUp: true,
	}) {
		t.Fatalf("read %+v", got)
	}

	users := persistence.NewUserRepository(db)
	add := func() *user.User {
		name, _ := user.ParseUsername("wx_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")[20:])
		u, err := user.Import(uuid.NewV7(), shop.PoolID(), []user.Claim{{Identifier: name}}, "", "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := users.Add(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	ada, grace := add(), add()
	repo := persistence.NewIdentityRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	byQR := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxopen", OpenID: "o-open"}, "")
	linked := identity.New(ada.ID(), shop.PoolID(), byQR, now)
	if err := repo.Add(ctx, linked); err != nil {
		t.Fatal(err)
	}
	found, err := repo.FindByOpenID(ctx, shop.PoolID(), "wxopen", "o-open")
	if err != nil || found.ID != linked.ID || found.OpenIDs["wxopen"] != "o-open" {
		t.Fatalf("by openid: %+v, %v", found, err)
	}
	if _, err := repo.FindByOpenID(ctx, shop.PoolID(), "wxmp", "o-open"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("another app's: %v", err)
	}
	// It gains its unionid and the Official Account's openid.
	inWeChat := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-mp", UnionID: "u-ada"}, "")
	if err := identity.Remember(ctx, repo, found, inWeChat); err != nil {
		t.Fatal(err)
	}
	again, err := identity.Find(ctx, repo, shop.PoolID(), inWeChat)
	if err != nil || again.ID != linked.ID || again.UnionID() != "u-ada" || again.OpenIDs["wxmp"] != "o-mp" || again.OpenIDs["wxopen"] != "o-open" {
		t.Fatalf("found %+v, %v", again, err)
	}
	listed, err := repo.OfUser(ctx, ada.ID())
	if err != nil || len(listed) != 1 || len(listed[0].OpenIDs) != 2 {
		t.Fatalf("listed %+v, %v", listed, err)
	}
	if none, err := repo.OfUser(ctx, grace.ID()); err != nil || len(none) != 0 {
		t.Fatalf("none: %v, %v", none, err)
	}

	// No other identity of the pool takes its unionid or openids.
	other := identity.New(grace.ID(), shop.PoolID(), identity.NewWeChat("wechat", app.WeChatIssuer,
		identity.WeChat{AppID: "wxmp", OpenID: "o-mp"}, ""), now)
	if err := repo.Add(ctx, other); !errors.Is(err, identity.ErrTaken) {
		t.Fatalf("an openid taken: %v", err)
	}
	other = identity.New(grace.ID(), shop.PoolID(), identity.NewWeChat("wechat", app.WeChatIssuer,
		identity.WeChat{AppID: "wxmp", OpenID: "o-grace"}, ""), now)
	if err := repo.Add(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetOpenID(ctx, other, "wxopen", "o-open"); !errors.Is(err, identity.ErrTaken) {
		t.Fatalf("an openid taken: %v", err)
	}
	if err := repo.SetSubject(ctx, other, "unionid:u-ada"); !errors.Is(err, identity.ErrTaken) {
		t.Fatalf("a unionid taken: %v", err)
	}
	if err := repo.SetSubject(ctx, &identity.Identity{ID: uuid.NewV7()}, "x"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("an unknown identity: %v", err)
	}
	// Disconnecting it frees its openids.
	if err := repo.Delete(ctx, ada.ID(), linked.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.FindByOpenID(ctx, shop.PoolID(), "wxopen", "o-open"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("after deleting: %v", err)
	}

	// A flow keeps its WeChat app.
	flows := persistence.NewFlowRepository(db)
	_, digest := identity.NewToken()
	if err := flows.Add(ctx, &identity.Flow{Digest: digest, AppID: shop.ID(), Provider: "wechat", Variant: app.WeChatMP, ExpiresAt: now.Add(time.Minute),
		External: &inWeChat}); err != nil {
		t.Fatal(err)
	}
	f, err := flows.Take(ctx, digest)
	if err != nil || f.Variant != app.WeChatMP || f.External.WeChat == nil || f.External.WeChat.UnionID != "u-ada" {
		t.Fatalf("flow %+v, %v", f, err)
	}
}
