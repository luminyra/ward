//go:build integration

package persistence_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestSignOnAndCodes(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	a, ada := enrollee(t, db)
	apps := persistence.NewAppRepository(db)
	redirects := app.Redirects{URIs: []string{"https://example.com/callback", "com.example.app:/callback"}, PostLogoutURIs: []string{"https://example.com/"}}
	if err := apps.Update(ctx, a.ID(), func(a *app.App) error { return a.SetRedirects(redirects) }); err != nil {
		t.Fatal(err)
	}
	stored, err := apps.Get(ctx, a.ID())
	if err != nil || !stored.AllowsRedirect(redirects.URIs[0]) || !stored.AllowsRedirect(redirects.URIs[1]) || !stored.AllowsPostLogout(redirects.PostLogoutURIs[0]) {
		t.Fatalf("got %+v, %v", stored.Redirects(), err)
	}

	sessions := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 24 * time.Hour}
	signOn, _ := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, policy)
	signOn.MakeSignOn()
	started, _ := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, policy)
	started.StartFrom(signOn.ID())
	other, _ := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, policy)
	for _, s := range []*session.Session{signOn, started, other} {
		if err := sessions.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	found, err := sessions.Get(ctx, signOn.ID())
	if err != nil || !found.IsSignOn() || found.SignOnID() != (uuid.UUID{}) {
		t.Fatalf("the sign-on: %+v, %v", found, err)
	}
	if found, err = sessions.Get(ctx, started.ID()); err != nil || found.IsSignOn() || found.SignOnID() != signOn.ID() {
		t.Fatalf("the session: %+v, %v", found, err)
	}

	codes := persistence.NewCodeRepository(db)
	code, plain := oauth.NewCode(oauth.Grant{
		AppID: a.ID(), UserID: ada.ID(), SignOnID: signOn.ID(), RedirectURI: redirects.URIs[0], Challenge: "challenge", Nonce: "nonce",
		Scopes: []string{oauth.ScopeOpenID, oauth.ScopeEmail}, AuthTime: now,
	}, now)
	if err := codes.Add(ctx, code); err != nil {
		t.Fatal(err)
	}
	digest := seal.HashOpaqueToken(plain)
	refused := errors.New("refused")
	err = codes.Redeem(ctx, digest, func(c *oauth.Code) error {
		if c.AppID != a.ID() || c.UserID != ada.ID() || c.SignOnID != signOn.ID() || c.RedirectURI != redirects.URIs[0] ||
			c.Challenge != "challenge" || c.Nonce != "nonce" || !slices.Equal(c.Scopes, code.Scopes) || !c.AuthTime.Equal(now) ||
			!c.ExpiresAt.Equal(code.ExpiresAt) || c.Used {
			t.Errorf("got %+v", c)
		}
		c.Used = true
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatal(err)
	}
	// What fn refuses is not kept, and what it accepts is.
	use := func(c *oauth.Code) error {
		if c.Used {
			return oauth.ErrCodeReused
		}
		c.Used = true
		return nil
	}
	if err := codes.Redeem(ctx, digest, func(c *oauth.Code) error {
		c.SessionID = started.ID()
		return use(c)
	}); err != nil {
		t.Fatal(err)
	}
	if traded, err := codes.SessionOf(ctx, digest); err != nil || traded != started.ID() {
		t.Fatalf("traded for %v, %v", traded, err)
	}
	if _, err := codes.SessionOf(ctx, seal.HashOpaqueToken("unknown")); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Fatalf("an unknown code: %v", err)
	}
	if err := codes.Redeem(ctx, digest, func(c *oauth.Code) error {
		if c.SessionID != started.ID() {
			t.Errorf("traded for %v", c.SessionID)
		}
		return use(c)
	}); !errors.Is(err, oauth.ErrCodeReused) {
		t.Fatalf("again: %v", err)
	}
	if err := codes.Redeem(ctx, seal.HashOpaqueToken("unknown"), use); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Fatalf("unknown: %v", err)
	}
	// A code is kept past its expiry long enough to know a reuse.
	if n, err := codes.DeleteExpired(ctx, code.ExpiresAt); err != nil || n != 0 {
		t.Fatalf("removed %d, %v", n, err)
	}
	if err := codes.Redeem(ctx, digest, use); !errors.Is(err, oauth.ErrCodeReused) {
		t.Fatalf("kept: %v", err)
	}
	if n, err := codes.DeleteExpired(ctx, code.ExpiresAt.Add(2*time.Hour)); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	if err := codes.Redeem(ctx, digest, use); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Fatalf("removed: %v", err)
	}

	// The sign-on's row stays while what it started is open.
	if _, err := sessions.End(ctx, ada.ID(), signOn.ID(), now, session.Replaced); err != nil {
		t.Fatal(err)
	}
	if n, err := sessions.DeleteExpired(ctx, now.Add(48*time.Hour)); err != nil || n != 0 {
		t.Fatalf("removed %d, %v", n, err)
	}
	next, _ := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, policy)
	next.MakeSignOn()
	if err := sessions.Add(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err := sessions.MoveSignOn(ctx, ada.ID(), signOn.ID(), next.ID()); err != nil {
		t.Fatal(err)
	}
	if n, err := sessions.DeleteExpired(ctx, now.Add(48*time.Hour)); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	ended, err := sessions.EndSignOn(ctx, ada.ID(), next.ID(), now, session.Logout)
	if err != nil || len(ended) != 2 {
		t.Fatalf("ended %v, %v", ended, err)
	}
	open, err := sessions.OpenOfUser(ctx, ada.ID(), now)
	if err != nil || len(open) != 1 || open[0].ID() != other.ID() {
		t.Fatalf("open %v, %v", open, err)
	}
}
