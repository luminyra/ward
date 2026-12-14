package apps_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// store keeps apps and keys in memory. Updates work on the stored value, so
// a failed update would leave changes behind; the tests below check results,
// not rollback, which the PostgreSQL tests cover.
type store struct {
	apps map[uuid.UUID]*app.App
	keys map[uuid.UUID]*app.SecretKey
	err  error
}

func newStore() *store {
	return &store{apps: map[uuid.UUID]*app.App{}, keys: map[uuid.UUID]*app.SecretKey{}}
}

func (s *store) Add(_ context.Context, a *app.App) error {
	if s.err != nil {
		return s.err
	}
	s.apps[a.ID()] = a
	return nil
}

func (s *store) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if a, ok := s.apps[id]; ok {
		return a, nil
	}
	return nil, app.ErrNotFound
}

func (s *store) Update(ctx context.Context, id uuid.UUID, fn func(*app.App) error) error {
	a, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	return fn(a)
}

func (s *store) Delete(ctx context.Context, id uuid.UUID, confirm func(*app.App) error) error {
	a, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := confirm(a); err != nil {
		return err
	}
	delete(s.apps, id)
	return nil
}

type keyStore struct{ *store }

func (s keyStore) Add(_ context.Context, k *app.SecretKey) error {
	if s.err != nil {
		return s.err
	}
	s.keys[k.ID()] = k
	return nil
}

func (s keyStore) Update(_ context.Context, appID, keyID uuid.UUID, fn func(*app.SecretKey) error) error {
	k, ok := s.keys[keyID]
	if !ok || k.AppID() != appID {
		return app.ErrSecretKeyNotFound
	}
	return fn(k)
}

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// cache records what it is told to forget.
type cache struct{ got []string }

func (c *cache) ForgetApp(id uuid.UUID) { c.got = append(c.got, "app "+id.String()) }
func (c *cache) ForgetOrigins()         { c.got = append(c.got, "origins") }
func (c *cache) ForgetSecretKey(digest app.Digest) {
	c.got = append(c.got, "key "+string(digest[:]))
}

// forgot returns what was forgotten since the last call.
func (c *cache) forgot() []string {
	got := c.got
	c.got = nil
	return got
}

func TestManager(t *testing.T) {
	s := newStore()
	ctx := t.Context()
	c := &cache{}
	manager := &apps.Manager{Apps: s, Keys: keyStore{s}, Cache: c, Clock: clock.Fixed(now)}
	forgot := func(what ...string) {
		t.Helper()
		if got := c.forgot(); !slices.Equal(got, what) {
			t.Fatalf("forgot %q, want %q", got, what)
		}
	}

	a, err := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil || a.Name() != "Shop" || !a.CreatedAt().Equal(now) || s.apps[a.ID()] != a {
		t.Fatalf("create: %v", err)
	}
	forgot("app " + a.ID().String())
	if _, err := manager.Create(ctx, apps.NewApp{Name: " "}); err == nil {
		t.Fatal("an app without a name was created")
	}
	forgot()

	got, err := manager.SetAllowedOrigins(ctx, a.ID(), []string{"https://shop.example.com"})
	if err != nil || !slices.Equal(got.AllowedOrigins(), []app.Origin{"https://shop.example.com"}) {
		t.Fatalf("set origins: %v", err)
	}
	forgot("app "+a.ID().String(), "origins")
	// A failed change may have been partly applied: forget anyway.
	if _, err := manager.SetAllowedOrigins(ctx, a.ID(), []string{"ftp://x"}); err == nil {
		t.Fatal("an invalid origin was accepted")
	}
	forgot("app "+a.ID().String(), "origins")

	got, err = manager.SetEmailLinks(ctx, a.ID(), apps.EmailLinks{VerifyEmail: "https://shop.example.com/verify"})
	if err != nil || got.EmailLinks() != (app.EmailLinks{VerifyEmail: "https://shop.example.com/verify"}) {
		t.Fatalf("set links: %v", err)
	}
	forgot("app " + a.ID().String())
	if _, err := manager.SetEmailLinks(ctx, a.ID(), apps.EmailLinks{ResetPassword: "ftp://x"}); err == nil {
		t.Fatal("an invalid link was accepted")
	}
	unknown := uuid.NewV7()
	if _, err := manager.SetEmailLinks(ctx, unknown, apps.EmailLinks{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("links were set on an unknown app")
	}
	c.forgot()

	got, err = manager.SetWebhook(ctx, a.ID(), "https://shop.example.com/hooks")
	if err != nil || got.Webhook().URL != "https://shop.example.com/hooks" || got.Webhook().Secret == "" {
		t.Fatalf("set webhook: %v", err)
	}
	forgot("app " + a.ID().String())
	if _, err := manager.SetWebhook(ctx, a.ID(), "http://shop.example.com/hooks"); err == nil {
		t.Fatal("a webhook in the clear was accepted")
	}
	if _, err := manager.SetWebhook(ctx, unknown, ""); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("a webhook was set on an unknown app")
	}
	c.forgot()

	policy := session.LoginPolicy{Rules: []session.PlatformRule{{Platform: session.IOS, Conflict: session.Replace}}, MaxSessions: 5}
	got, err = manager.SetLoginPolicy(ctx, a.ID(), policy)
	if err != nil || got.LoginPolicy().MaxSessions != 5 || len(got.LoginPolicy().Rules) != 1 {
		t.Fatalf("set login policy: %v", err)
	}
	forgot("app " + a.ID().String())
	if _, err := manager.SetLoginPolicy(ctx, a.ID(), session.LoginPolicy{MaxSessions: -1}); err == nil {
		t.Fatal("a negative limit was accepted")
	}
	if _, err := manager.SetLoginPolicy(ctx, unknown, session.LoginPolicy{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("a policy was set on an unknown app")
	}
	c.forgot()

	created, err := manager.CreateSecretKey(ctx, a.ID())
	if err != nil || created.Key.AppID() != a.ID() {
		t.Fatalf("create key: %v", err)
	}
	if digest, _ := app.DigestOf(created.Secret); digest != created.Key.Digest() {
		t.Fatal("the returned secret does not match the stored digest")
	}
	forgot()

	revoked, err := manager.RevokeSecretKey(ctx, a.ID(), created.Key.ID())
	if err != nil || revoked.RevokedAt() == nil || !revoked.RevokedAt().Equal(now) {
		t.Fatalf("revoke: %v", err)
	}
	digest := created.Key.Digest()
	forgot("key " + string(digest[:]))

	other, _ := manager.Create(ctx, apps.NewApp{Name: "Blog"})
	for name, err := range map[string]error{
		"origins of unknown app": second(manager.SetAllowedOrigins(ctx, unknown, nil)),
		"key for unknown app":    second(manager.CreateSecretKey(ctx, unknown)),
		"revoke for unknown app": second(manager.RevokeSecretKey(ctx, unknown, created.Key.ID())),
	} {
		if !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", name, err)
		}
	}
	for name, err := range map[string]error{
		"unknown key":        second(manager.RevokeSecretKey(ctx, a.ID(), uuid.NewV7())),
		"key of another app": second(manager.RevokeSecretKey(ctx, other.ID(), created.Key.ID())),
	} {
		if !errors.Is(err, app.ErrSecretKeyNotFound) {
			t.Errorf("%s: got %v, want ErrSecretKeyNotFound", name, err)
		}
	}

	s.err = errors.New("database down")
	if _, err := manager.Create(ctx, apps.NewApp{Name: "Shop"}); !errors.Is(err, s.err) {
		t.Fatal("a store failure was hidden from Create")
	}
	if _, err := manager.CreateSecretKey(ctx, a.ID()); !errors.Is(err, s.err) {
		t.Fatal("a store failure was hidden from CreateSecretKey")
	}
}

func second[T any](_ T, err error) error { return err }

// reads answers the secret keys of an app from the store.
type reads struct {
	apps.ReadModel
	*store
	err error
}

func (r reads) SecretKeysOfApp(_ context.Context, appID uuid.UUID) ([]*app.SecretKey, error) {
	var keys []*app.SecretKey
	for _, k := range r.keys {
		if k.AppID() == appID {
			keys = append(keys, k)
		}
	}
	return keys, r.err
}

func TestRenameAndDelete(t *testing.T) {
	s := newStore()
	ctx := t.Context()
	c := &cache{}
	manager := &apps.Manager{Apps: s, Keys: keyStore{s}, Reads: reads{store: s}, Cache: c, Clock: clock.Fixed(now)}
	a, _ := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	created, err := manager.CreateSecretKey(ctx, a.ID())
	if err != nil {
		t.Fatal(err)
	}
	c.forgot()

	if got, err := manager.Rename(ctx, a.ID(), " Store "); err != nil || got.Name() != "Store" {
		t.Fatalf("rename: %v", err)
	}
	if !slices.Equal(c.forgot(), []string{"app " + a.ID().String()}) {
		t.Fatal("the renamed app stayed cached")
	}
	if _, err := manager.Rename(ctx, a.ID(), " "); err == nil {
		t.Fatal("an app lost its name")
	}
	c.forgot()

	if err := manager.Delete(ctx, a.ID(), "Shop"); err == nil || s.apps[a.ID()] == nil {
		t.Fatal("an app was deleted under another name")
	}
	c.forgot()
	if err := manager.Delete(ctx, a.ID(), "Store"); err != nil || s.apps[a.ID()] != nil {
		t.Fatalf("delete: %v", err)
	}
	digest := created.Key.Digest()
	if got := c.forgot(); !slices.Equal(got, []string{"app " + a.ID().String(), "origins", "key " + string(digest[:])}) {
		t.Fatalf("forgot %q", got)
	}
	if err := manager.Delete(ctx, a.ID(), "Store"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
	broken := errors.New("database down")
	manager.Reads = reads{store: s, err: broken}
	if err := manager.Delete(ctx, a.ID(), "Store"); !errors.Is(err, broken) {
		t.Fatalf("got %v", err)
	}
}
