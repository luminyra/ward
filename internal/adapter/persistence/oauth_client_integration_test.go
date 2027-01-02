//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestRegisteredClients(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	a, ada := enrollee(t, db)
	clients, sessions, codes := persistence.NewClientRepository(db), persistence.NewSessionRepository(db), persistence.NewCodeRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	register := func(at time.Time) *oauth.Client {
		t.Helper()
		c, err := oauth.NewClient("Claude Code (deck)", []string{"http://localhost:3118/callback", "https://claude.example.test/callback"}, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := clients.Add(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	known := func(c *oauth.Client) bool {
		t.Helper()
		_, err := clients.Get(ctx, c.ID)
		if err != nil && !errors.Is(err, oauth.ErrUnknownClient) {
			t.Fatal(err)
		}
		return err == nil
	}
	c := register(now)
	if got, err := clients.Get(ctx, c.ID); err != nil || got.ID != c.ID || got.Name != c.Name || !slices.Equal(got.RedirectURIs, c.RedirectURIs) || !got.CreatedAt.Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := clients.Use(ctx, uuid.New(), now); !errors.Is(err, oauth.ErrUnknownClient) {
		t.Fatalf("an unknown client: %v", err)
	}

	// A session and a code keep whose they are.
	const resource = "https://deck.example.test/mcp"
	signOn, _ := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, session.Policy{Idle: 400 * 24 * time.Hour, Lifetime: 400 * 24 * time.Hour})
	signOn.MakeSignOn()
	its, refresh := session.Start(uuid.NewV7(), a.ID(), ada.ID(), now, session.Policy{Idle: 400 * 24 * time.Hour, Lifetime: 400 * 24 * time.Hour})
	its.GiveTo(c.ID, resource)
	for _, s := range []*session.Session{signOn, its} {
		if err := sessions.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := sessions.Get(ctx, signOn.ID()); err != nil || found.ClientID() != (uuid.UUID{}) || found.Resource() != "" {
		t.Fatalf("an app's own: %+v, %v", found, err)
	}
	err := sessions.UpdateByToken(ctx, seal.HashOpaqueToken(refresh), func(_ context.Context, s *session.Session, _ session.Presented) error {
		if s.ClientID() != c.ID || s.Resource() != resource {
			t.Errorf("by token: %v %q", s.ClientID(), s.Resource())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if open, err := sessions.OpenOfUser(ctx, ada.ID(), now); err != nil || !slices.ContainsFunc(open, func(s *session.Session) bool { return s.ClientID() == c.ID && s.Resource() == resource }) {
		t.Fatalf("open %v, %v", open, err)
	}
	acme := uuid.New()
	code, plain := oauth.NewCode(oauth.Grant{AppID: a.ID(), UserID: ada.ID(), SignOnID: signOn.ID(), AuthTime: now, ClientID: c.ID, Resource: resource, OrganizationID: acme}, now)
	if err := codes.Add(ctx, code); err != nil {
		t.Fatal(err)
	}
	if err := codes.Redeem(ctx, seal.HashOpaqueToken(plain), func(found *oauth.Code) error {
		if found.OrganizationID != acme {
			t.Errorf("organization %v", found.OrganizationID)
		}
		return found.IssuedTo(c.ID, resource)
	}); err != nil {
		t.Fatalf("the code: %v", err)
	}

	// One that nobody allowed anything goes after a week, and one that was used
	// stays while it has a session, however old.
	idle := register(now)
	if err := clients.Use(ctx, c.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := clients.DeleteExpired(ctx, now.Add(oauth.UnusedClientLifetime-time.Second)); err != nil || !known(idle) {
		t.Fatalf("too soon: %v", err)
	}
	if n, err := clients.DeleteExpired(ctx, now.Add(oauth.UnusedClientLifetime)); err != nil || n != 1 || known(idle) || !known(c) {
		t.Fatalf("removed %d, %v", n, err)
	}
	if n, err := clients.DeleteExpired(ctx, now.Add(oauth.UsedClientLifetime)); err != nil || n != 0 {
		t.Fatalf("with a session, removed %d, %v", n, err)
	}
	if _, err := sessions.End(ctx, ada.ID(), its.ID(), now, session.Logout); err != nil {
		t.Fatal(err)
	}
	if n, err := clients.DeleteExpired(ctx, now.Add(oauth.UsedClientLifetime)); err != nil || n != 1 || known(c) {
		t.Fatalf("without one, removed %d, %v", n, err)
	}

	// However many register, only so many are kept, the oldest going first; one
	// that was used is not among them.
	used, oldest := register(now.Add(-2*time.Hour)), register(now.Add(-time.Hour))
	if err := clients.Use(ctx, used.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO oauth_clients (id, name, redirect_uris, created_at)
		SELECT gen_random_uuid(), 'x', 'http://localhost/', @now FROM generate_series(1, @n::int)`, cask.Args{"now": now, "n": oauth.MaxUnusedClients - 1}); err != nil {
		t.Fatal(err)
	}
	if !known(oldest) {
		t.Fatal("full, but not over")
	}
	newest := register(now.Add(time.Second))
	count, err := db.Get[int](ctx, `SELECT count(*) FROM oauth_clients WHERE used_at IS NULL`, cask.Args{})
	if err != nil || count != oauth.MaxUnusedClients || known(oldest) || !known(newest) || !known(used) {
		t.Fatalf("kept %d, %v", count, err)
	}
}
