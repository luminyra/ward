package accounts_test

import (
	"errors"
	"strconv"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/user"
)

func withProviders(t *testing.T, w *world) {
	t.Helper()
	for _, p := range []app.Provider{
		{ID: "wechat", Name: "WeChat", Kind: app.WeChat, WeChat: app.WeChatApps{
			Open: app.WeChatApp{AppID: "wxopen", Secret: "s"}, MP: app.WeChatApp{AppID: "wxmp", Secret: "m"},
		}},
		{ID: "google", Name: "Google", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s"},
	} {
		if err := w.app.SetProvider(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportIdentity(t *testing.T) {
	w := newWorld(t)
	withProviders(t, w)
	o := w.operator()
	ada := w.register("ada@example.test", user.Active, true)
	wechat := accounts.ImportedIdentity{Provider: "wechat", UnionID: "u-ada", OpenIDs: map[string]string{"wxmp": "o-mp"}}

	linked, err := o.ImportIdentity(t.Context(), w.app.ID(), ada.ID(), wechat)
	if err != nil || linked.Subject != "unionid:u-ada" || linked.OpenIDs["wxmp"] != "o-mp" || linked.Issuer != app.WeChatIssuer || !linked.CreatedAt.Equal(now) {
		t.Fatalf("got %+v, %v", linked, err)
	}
	if len(w.mail) != 0 || len(w.events) != 1 || w.events[0].Kind != activity.IdentityLinked {
		t.Fatalf("%d mails, events %v", len(w.mail), w.events)
	}
	// Again, with an openid more, adds the openid.
	wechat.OpenIDs = map[string]string{"wxmp": "o-mp", "wxmini": "o-mini"}
	again, err := o.ImportIdentity(t.Context(), w.app.ID(), ada.ID(), wechat)
	if err != nil || again.ID != linked.ID || again.OpenIDs["wxmini"] != "o-mini" || len(w.links.Identities) != 1 || len(w.events) != 1 {
		t.Fatalf("again: %+v, %v", again, err)
	}
	listed, err := o.ListIdentities(t.Context(), w.app.ID(), ada.ID())
	if err != nil || len(listed) != 1 || listed[0].OpenIDs["wxmini"] != "o-mini" {
		t.Fatalf("listed %v, %v", listed, err)
	}
	// A sign-in by the imported openid alone finds it.
	found, err := identity.Find(t.Context(), w.links, ada.PoolID(),
		identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-mp"}, ""))
	if err != nil || found.ID != linked.ID {
		t.Fatalf("found %+v, %v", found, err)
	}

	// Another account cannot have it, nor one of its openids.
	grace := w.register("grace@example.test", user.Active, true)
	for name, i := range map[string]accounts.ImportedIdentity{
		"the unionid":    {Provider: "wechat", UnionID: "u-ada"},
		"an openid":      {Provider: "wechat", UnionID: "u-grace", OpenIDs: map[string]string{"wxmp": "o-mp"}},
		"an openid only": {Provider: "wechat", OpenIDs: map[string]string{"wxmini": "o-mini"}},
	} {
		if _, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), i); !errors.Is(err, identity.ErrTaken) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// One imported by its openid gains its unionid later.
	kept, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{Provider: "wechat", OpenIDs: map[string]string{"wxmp": "o-grace"}})
	if err != nil || kept.Subject != "openid:wxmp:o-grace" {
		t.Fatalf("by openid: %+v, %v", kept, err)
	}
	gained, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{
		Provider: "wechat", UnionID: "u-grace", OpenIDs: map[string]string{"wxmp": "o-grace", "wxopen": "o-open-grace"},
	})
	if err != nil || gained.ID != kept.ID || gained.Subject != "unionid:u-grace" || gained.OpenIDs["wxopen"] != "o-open-grace" {
		t.Fatalf("gained: %+v, %v", gained, err)
	}

	// An OpenID Provider's subject.
	google, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{Provider: "google", Subject: "g-1", Email: "g@example.test"})
	if err != nil || google.Subject != "g-1" || google.Issuer != "https://accounts.google.com" || google.Email != "g@example.test" {
		t.Fatalf("google: %+v, %v", google, err)
	}

	for name, i := range map[string]accounts.ImportedIdentity{
		"an unknown provider":           {Provider: "nope", Subject: "x"},
		"no subject":                    {Provider: "google"},
		"a unionid of Google":           {Provider: "google", Subject: "x", UnionID: "u"},
		"openids of Google":             {Provider: "google", Subject: "x", OpenIDs: map[string]string{"a": "b"}},
		"nothing of WeChat":             {Provider: "wechat"},
		"a subject of WeChat":           {Provider: "wechat", Subject: "x", UnionID: "u"},
		"a bad unionid":                 {Provider: "wechat", UnionID: "u u"},
		"a bad openid":                  {Provider: "wechat", OpenIDs: map[string]string{"wxmp": "o o"}},
		"a bad AppID":                   {Provider: "wechat", OpenIDs: map[string]string{"wx mp": "o"}},
		"too long an address of WeChat": {Provider: "wechat", UnionID: "u", Email: string(make([]byte, 300))},
	} {
		_, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), i)
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := map[string]string{}
	for k := range 21 {
		many["wx"+strconv.Itoa(k)] = "o"
	}
	if _, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{Provider: "wechat", OpenIDs: many}); err == nil {
		t.Error("too many openids were taken")
	}
	if _, err := o.ImportIdentity(t.Context(), w.app.ID(), uuid.NewV7(), wechat); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("an unknown user: %v", err)
	}
	if _, err := o.ImportIdentity(t.Context(), w.other.ID(), ada.ID(), accounts.ImportedIdentity{Provider: "nope"}); err == nil {
		t.Error("an app without the provider")
	}
	if _, err := o.ImportIdentity(t.Context(), uuid.NewV7(), ada.ID(), wechat); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("an unknown app: %v", err)
	}
	if _, err := o.ListIdentities(t.Context(), w.app.ID(), uuid.NewV7()); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("an unknown user's: %v", err)
	}
	for k := range identity.MaxPerUser - 2 {
		if _, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{Provider: "google", Subject: strconv.Itoa(k)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := o.ImportIdentity(t.Context(), w.app.ID(), grace.ID(), accounts.ImportedIdentity{Provider: "google", Subject: "more"}); !errors.Is(err, identity.ErrTooMany) {
		t.Errorf("one more than the most: %v", err)
	}
	w.links.Err = errors.New("database down")
	if _, err := o.ImportIdentity(t.Context(), w.app.ID(), ada.ID(), wechat); !errors.Is(err, w.links.Err) {
		t.Errorf("got %v", err)
	}
}

func TestCreateUserWithIdentities(t *testing.T) {
	w := newWorld(t)
	withProviders(t, w)
	o := w.operator()
	// A username alone does, with a WeChat identity to sign in with.
	u, err := o.Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "ada", Identities: []accounts.ImportedIdentity{
		{Provider: "wechat", UnionID: "u-ada", OpenIDs: map[string]string{"wxmp": "o-mp"}},
		{Provider: "google", Subject: "g-ada"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := o.ListIdentities(t.Context(), w.app.ID(), u.ID())
	if err != nil || len(listed) != 2 {
		t.Fatalf("got %v, %v", listed, err)
	}
	// One taken undoes the whole user.
	before := len(w.users)
	if _, err := o.Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "grace", Identities: []accounts.ImportedIdentity{
		{Provider: "wechat", UnionID: "u-ada"},
	}}); !errors.Is(err, identity.ErrTaken) || len(w.users) != before {
		t.Fatalf("taken: %v, %d users", err, len(w.users))
	}
	_, err = o.Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "grace", Identities: []accounts.ImportedIdentity{
		{Provider: "nope"},
	}})
	if ve, ok := errors.AsType[*veto.Error](err); !ok || ve.Violations[0].Field != "identities[0].provider" {
		t.Fatalf("an unknown provider: %v", err)
	}
	many := make([]accounts.ImportedIdentity, identity.MaxPerUser+1)
	_, err = o.Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "grace", Identities: many})
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Fatalf("too many: %v", err)
	}
	_, err = o.Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "grace"})
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Fatalf("a username alone, with no way in: %v", err)
	}
}

func TestLinkingWeChatRemembersOpenIDs(t *testing.T) {
	w := newWorld(t)
	withProviders(t, w)
	u, _ := w.signedIn()
	s := w.service()
	byQR := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxopen", OpenID: "o-open", UnionID: "u"}, "")
	inWeChat := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-mp", UnionID: "u"}, "")
	for _, e := range []identity.External{byQR, inWeChat} {
		if err := s.LinkIdentity(t.Context(), w.app.ID(), u.ID(), e); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range w.links.Identities {
		if i.OpenIDs["wxopen"] != "o-open" || i.OpenIDs["wxmp"] != "o-mp" {
			t.Fatalf("got %+v", i)
		}
	}
	if len(w.links.Identities) != 1 {
		t.Fatalf("%d identities", len(w.links.Identities))
	}
}
