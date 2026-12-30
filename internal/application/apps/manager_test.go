package apps_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/activity"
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
	if err := fn(a); err != nil {
		return err
	}
	for _, other := range s.apps {
		if other.PoolID() == a.PoolID() {
			_ = other.SetAdmission(a.Admission())
		}
	}
	return nil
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
	audit := &iconStore{}
	manager := &apps.Manager{Apps: s, Keys: keyStore{s}, Cache: c, Clock: clock.Fixed(now), Tx: audit, Events: eventStore{iconStore: audit}}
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

	created, err := manager.CreateSecretKey(ctx, a.ID(), false, uuid.UUID{})
	if err != nil || created.Key.AppID() != a.ID() {
		t.Fatalf("create key: %v", err)
	}
	if digest, _ := app.DigestOf(created.Secret); digest != created.Key.Digest() {
		t.Fatal("the returned secret does not match the stored digest")
	}
	forgot()

	revoked, err := manager.RevokeSecretKey(ctx, a.ID(), created.Key.ID(), uuid.UUID{})
	if err != nil || revoked.RevokedAt() == nil || !revoked.RevokedAt().Equal(now) {
		t.Fatalf("revoke: %v", err)
	}
	digest := created.Key.Digest()
	forgot("key " + string(digest[:]))

	other, _ := manager.Create(ctx, apps.NewApp{Name: "Blog"})
	for name, err := range map[string]error{
		"origins of unknown app": second(manager.SetAllowedOrigins(ctx, unknown, nil)),
		"key for unknown app":    second(manager.CreateSecretKey(ctx, unknown, false, uuid.UUID{})),
		"revoke for unknown app": second(manager.RevokeSecretKey(ctx, unknown, created.Key.ID(), uuid.UUID{})),
	} {
		if !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", name, err)
		}
	}
	for name, err := range map[string]error{
		"unknown key":        second(manager.RevokeSecretKey(ctx, a.ID(), uuid.NewV7(), uuid.UUID{})),
		"key of another app": second(manager.RevokeSecretKey(ctx, other.ID(), created.Key.ID(), uuid.UUID{})),
	} {
		if !errors.Is(err, app.ErrSecretKeyNotFound) {
			t.Errorf("%s: got %v, want ErrSecretKeyNotFound", name, err)
		}
	}

	s.err = errors.New("database down")
	if _, err := manager.Create(ctx, apps.NewApp{Name: "Shop"}); !errors.Is(err, s.err) {
		t.Fatal("a store failure was hidden from Create")
	}
	if _, err := manager.CreateSecretKey(ctx, a.ID(), false, uuid.UUID{}); !errors.Is(err, s.err) {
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
	audit := &iconStore{}
	manager := &apps.Manager{Apps: s, Keys: keyStore{s}, Reads: reads{store: s}, Cache: c, Clock: clock.Fixed(now), Tx: audit, Events: eventStore{iconStore: audit}}
	a, _ := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	created, err := manager.CreateSecretKey(ctx, a.ID(), false, uuid.UUID{})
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

// hookStore keeps webhooks in memory.
type hookStore struct {
	hooks map[uuid.UUID]*app.Webhook
	err   error
}

func (h *hookStore) Add(_ context.Context, w *app.Webhook) error {
	if h.err != nil {
		return h.err
	}
	h.hooks[w.ID()] = w
	return nil
}

func (h *hookStore) Get(_ context.Context, appID, id uuid.UUID) (*app.Webhook, error) {
	if w, ok := h.hooks[id]; ok && w.AppID() == appID {
		return w, nil
	}
	return nil, app.ErrWebhookNotFound
}

func (h *hookStore) List(_ context.Context, appID uuid.UUID) ([]*app.Webhook, error) {
	var out []*app.Webhook
	for _, w := range h.hooks {
		if w.AppID() == appID {
			out = append(out, w)
		}
	}
	return out, h.err
}

func (h *hookStore) Update(ctx context.Context, appID, id uuid.UUID, fn func(*app.Webhook) error) error {
	w, err := h.Get(ctx, appID, id)
	if err != nil {
		return err
	}
	return fn(w)
}

func (h *hookStore) Delete(ctx context.Context, appID, id uuid.UUID) error {
	if _, err := h.Get(ctx, appID, id); err != nil {
		return err
	}
	delete(h.hooks, id)
	return nil
}

type appReads struct {
	apps.ReadModel
	*store
}

func (r appReads) AppByID(ctx context.Context, id uuid.UUID) (*app.App, error) { return r.Get(ctx, id) }

func TestManagerWebhooks(t *testing.T) {
	s, hooks := newStore(), &hookStore{hooks: map[uuid.UUID]*app.Webhook{}}
	ctx := t.Context()
	manager := &apps.Manager{Apps: s, Reads: appReads{store: s}, Webhooks: hooks, Cache: &cache{}, Clock: clock.Fixed(now)}
	a, _ := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	unknown := uuid.NewV7()

	w, err := manager.CreateWebhook(ctx, a.ID(), app.WebhookSpec{URL: "https://shop.example.com/hooks", EventTypes: []string{"user.*"}}, true)
	if err != nil || w.AppID() != a.ID() || w.Secret() == "" || !w.CreatedAt().Equal(now) || hooks.hooks[w.ID()] != w {
		t.Fatalf("create: %v", err)
	}
	if _, err := manager.CreateWebhook(ctx, a.ID(), app.WebhookSpec{URL: "http://shop.example.com/hooks"}, true); err == nil {
		t.Fatal("a webhook in the clear was accepted")
	}
	if list, err := manager.ListWebhooks(ctx, a.ID()); err != nil || len(list) != 1 {
		t.Fatalf("list: %v, %v", list, err)
	}
	if _, err := manager.ListWebhooks(ctx, unknown); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("list of an unknown app: %v", err)
	}
	if got, err := manager.GetWebhook(ctx, a.ID(), w.ID()); err != nil || got != w {
		t.Fatalf("get: %v", err)
	}

	url, types, off := "http://chat/hooks", []string{}, false
	got, err := manager.UpdateWebhook(ctx, a.ID(), w.ID(), apps.WebhookChange{URL: &url, EventTypes: &types, Enabled: &off})
	if err != nil || got.URL() != url || len(got.EventTypes()) != 0 || got.Enabled() {
		t.Fatalf("update: %v", err)
	}
	text := "the chat service"
	if got, err := manager.UpdateWebhook(ctx, a.ID(), w.ID(), apps.WebhookChange{Description: &text}); err != nil || got.Description() != text || got.URL() != url {
		t.Fatalf("update the description: %v", err)
	}
	bad := "ftp://x"
	if _, err := manager.UpdateWebhook(ctx, a.ID(), w.ID(), apps.WebhookChange{URL: &bad}); err == nil {
		t.Fatal("an invalid URL was accepted")
	}
	if _, err := manager.UpdateWebhook(ctx, unknown, w.ID(), apps.WebhookChange{}); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("update of another app's: %v", err)
	}

	old := w.Secret()
	rotated, secret, err := manager.RotateWebhookSecret(ctx, a.ID(), w.ID())
	if err != nil || secret == old || rotated.Secret() != secret || !slices.Equal(rotated.Secrets(now), []string{secret, old}) {
		t.Fatalf("rotate: %v", err)
	}
	if _, _, err := manager.RotateWebhookSecret(ctx, unknown, w.ID()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("rotate another app's: %v", err)
	}
	if err := manager.DeleteWebhook(ctx, a.ID(), w.ID()); err != nil || len(hooks.hooks) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if err := manager.DeleteWebhook(ctx, a.ID(), w.ID()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	hooks.err = errors.New("database down")
	if _, err := manager.CreateWebhook(ctx, a.ID(), app.WebhookSpec{URL: "https://shop.example.com/hooks"}, false); !errors.Is(err, hooks.err) {
		t.Fatalf("a store failure: %v", err)
	}
}

// Who made and revoked which key is kept with it, or neither is.
func TestSecretKeysAreRecorded(t *testing.T) {
	s, audit := newStore(), &iconStore{}
	m := &apps.Manager{Apps: s, Keys: keyStore{s}, Cache: &cache{}, Clock: clock.Fixed(now), Tx: audit, Events: eventStore{iconStore: audit}}
	from := activity.NewClient("192.0.2.7", "test")
	ctx, by := activity.WithClient(t.Context(), from), uuid.NewV7()
	a, _ := m.Create(ctx, apps.NewApp{Name: "Shop"})
	full, err := m.CreateSecretKey(ctx, a.ID(), false, by)
	if err != nil || full.Key.ReadOnly() {
		t.Fatalf("a full key: %v", err)
	}
	reads, err := m.CreateSecretKey(ctx, a.ID(), true, uuid.UUID{})
	if err != nil || !reads.Key.ReadOnly() {
		t.Fatalf("a key that only reads: %v", err)
	}
	if digest, _ := app.ReadOnlyDigestOf(reads.Secret); digest != reads.Key.Digest() {
		t.Fatal("the returned secret does not match the stored digest")
	}
	for range 2 { // again is no news.
		if _, err := m.RevokeSecretKey(ctx, a.ID(), reads.Key.ID(), by); err != nil {
			t.Fatal(err)
		}
	}
	want := []app.Event{
		{Kind: app.SecretKeyCreated, UserID: by, KeyHint: full.Key.Hint()},
		{Kind: app.ReadOnlyKeyCreated, KeyHint: reads.Key.Hint()},
		{Kind: app.SecretKeyRevoked, UserID: by, KeyHint: reads.Key.Hint()},
	}
	if len(audit.events) != len(want) {
		t.Fatalf("%d events", len(audit.events))
	}
	for i, e := range audit.events {
		if e.Kind != want[i].Kind || e.UserID != want[i].UserID || e.KeyHint != want[i].KeyHint || e.AppID != a.ID() || !e.At.Equal(now) || e.Client != from {
			t.Errorf("event %d: %+v", i, e)
		}
	}
	audit.err = errors.New("no room")
	if _, err := m.CreateSecretKey(ctx, a.ID(), false, by); !errors.Is(err, audit.err) {
		t.Errorf("a key without its event: %v", err)
	}
	if _, err := m.RevokeSecretKey(ctx, a.ID(), full.Key.ID(), by); !errors.Is(err, audit.err) {
		t.Errorf("a revocation without its event: %v", err)
	}
}
