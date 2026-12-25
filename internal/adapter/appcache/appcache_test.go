package appcache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/luminyra/memo/memotest"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
)

// counting answers lookups for one app and counts them.
type counting struct {
	apps.ReadModel
	mu      sync.Mutex
	app     *app.App
	digest  app.Digest
	origin  app.Origin
	calls   map[string]int
	failing bool
}

func (c *counting) count(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls[name]++
	if c.failing {
		return errors.New("database down")
	}
	return nil
}

func (c *counting) n(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[name]
}

func (c *counting) AppByID(_ context.Context, id uuid.UUID) (*app.App, error) {
	if err := c.count("app"); err != nil {
		return nil, err
	}
	if id != c.app.ID() {
		return nil, app.ErrNotFound
	}
	return c.app, nil
}

func (c *counting) AppBySecretKey(_ context.Context, digest app.Digest) (*app.App, error) {
	if err := c.count("key"); err != nil {
		return nil, err
	}
	if digest != c.digest {
		return nil, app.ErrNotFound
	}
	return c.app, nil
}

func (c *counting) OriginAllowed(_ context.Context, id uuid.UUID, origin app.Origin) (bool, error) {
	if err := c.count("origin"); err != nil {
		return false, err
	}
	return (id == c.app.ID() || id == uuid.UUID{}) && origin == c.origin, nil
}

func newCache(t *testing.T) (*ReadModel, *counting) {
	t.Helper()
	next := &counting{
		app:    app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, time.Now()),
		digest: app.Digest{1}, origin: "https://shop.example.test", calls: map[string]int{},
	}
	m, err := New(next, Config{TTL: 30 * time.Second, SecretKeyTTL: 5 * time.Second, Capacity: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, next
}

func TestReadModelCachesWhatItFindsAndWhatNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, next := newCache(t)
		ctx := t.Context()
		unknown := uuid.NewV7()
		for range 3 {
			if a, err := m.AppByID(ctx, next.app.ID()); err != nil || a != next.app {
				t.Fatalf("AppByID: %v", err)
			}
			if _, err := m.AppByID(ctx, unknown); !errors.Is(err, app.ErrNotFound) {
				t.Fatalf("an unknown app: %v", err)
			}
			if a, err := m.AppBySecretKey(ctx, next.digest); err != nil || a != next.app {
				t.Fatalf("AppBySecretKey: %v", err)
			}
			if _, err := m.AppBySecretKey(ctx, app.Digest{2}); !errors.Is(err, app.ErrNotFound) {
				t.Fatalf("an unknown key: %v", err)
			}
			for _, id := range []uuid.UUID{next.app.ID(), {}, unknown} {
				ok, err := m.OriginAllowed(ctx, id, next.origin)
				if err != nil || ok != (id != unknown) {
					t.Fatalf("OriginAllowed(%v): %v, %v", id, ok, err)
				}
			}
		}
		if next.n("app") != 2 || next.n("key") != 2 || next.n("origin") != 3 {
			t.Fatalf("lookups: %v", next.calls)
		}

		// Keys expire sooner than apps and origins.
		time.Sleep(6 * time.Second)
		_, _ = m.AppBySecretKey(ctx, next.digest)
		_, _ = m.AppByID(ctx, next.app.ID())
		if next.n("key") != 3 || next.n("app") != 2 {
			t.Fatalf("after 6s: %v", next.calls)
		}
		time.Sleep(30 * time.Second)
		_, _ = m.AppByID(ctx, next.app.ID())
		_, _ = m.OriginAllowed(ctx, next.app.ID(), next.origin)
		if next.n("app") != 3 || next.n("origin") != 4 {
			t.Fatalf("after the TTL: %v", next.calls)
		}
	})
}

func TestReadModelForgetsChangesAtOnce(t *testing.T) {
	m, next := newCache(t)
	ctx := t.Context()
	_, _ = m.AppByID(ctx, next.app.ID())
	_, _ = m.AppBySecretKey(ctx, next.digest)
	_, _ = m.OriginAllowed(ctx, next.app.ID(), next.origin)
	_, _ = m.OriginAllowed(ctx, uuid.UUID{}, next.origin)

	m.ForgetApp(next.app.ID())
	m.ForgetSecretKey(next.digest)
	m.ForgetOrigins()
	next.origin = "https://other.example.test"
	_, _ = m.AppByID(ctx, next.app.ID())
	if _, err := m.AppBySecretKey(ctx, next.digest); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{next.app.ID(), {}} {
		if ok, _ := m.OriginAllowed(ctx, id, "https://shop.example.test"); ok {
			t.Fatal("a removed origin was still allowed")
		}
	}
	if next.n("app") != 2 || next.n("key") != 2 || next.n("origin") != 4 {
		t.Fatalf("lookups: %v", next.calls)
	}
}

func TestReadModelDoesNotCacheFailures(t *testing.T) {
	m, next := newCache(t)
	next.failing = true
	for range 2 {
		if _, err := m.AppByID(t.Context(), next.app.ID()); err == nil || errors.Is(err, app.ErrNotFound) {
			t.Fatalf("a failure looked like an answer: %v", err)
		}
		if _, err := m.OriginAllowed(t.Context(), next.app.ID(), next.origin); err == nil {
			t.Fatal("a failure looked like an answer")
		}
	}
	if next.n("app") != 2 || next.n("origin") != 2 {
		t.Fatalf("failures were cached: %v", next.calls)
	}
}

// Lookups of random IDs keep the cache within its capacity.
func TestReadModelIsBounded(t *testing.T) {
	m, _ := newCache(t)
	for range 1000 {
		_, _ = m.AppByID(t.Context(), uuid.NewV7())
	}
	if n := m.apps.Len(); n > 100 {
		t.Fatalf("%d entries for a capacity of 100", n)
	}
}

func TestAppChangeRefreshesBothLookups(t *testing.T) {
	var ids, keys memotest.Bus
	_, db := newCache(t)
	replica := func() *ReadModel {
		m, err := New(db, Config{Capacity: 8, TTL: time.Hour, SecretKeyTTL: time.Hour, Apps: ids.NewBroadcaster(), Keys: keys.NewBroadcaster()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { m.Close() })
		return m
	}
	a, b := replica(), replica()
	ctx := t.Context()
	id := db.app.ID()
	b.AppByID(ctx, id)
	b.AppBySecretKey(ctx, db.digest)
	db.app = app.Restore(id, "Changed", nil, app.EmailLinks{}, time.Now())
	a.ForgetApp(id)
	byID, _ := b.AppByID(ctx, id)
	byKey, _ := b.AppBySecretKey(ctx, db.digest)
	if byID != db.app || byKey != db.app {
		t.Fatal("stale app")
	}
}

func TestCachedAppNeverLoads(t *testing.T) {
	m, next := newCache(t)
	directory := apps.Directory{Reads: m}
	id := next.app.ID()
	if _, ok := directory.CachedApp(id); ok || next.n("app") != 0 {
		t.Fatal("a cold app was looked up")
	}
	if _, err := directory.App(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if a, ok := directory.CachedApp(id); !ok || a.ID() != id {
		t.Fatal("missing cached app")
	}
	other := uuid.NewV7()
	if _, err := directory.App(t.Context(), other); !errors.Is(err, app.ErrNotFound) {
		t.Fatal(err)
	}
	if _, ok := directory.CachedApp(other); ok {
		t.Fatal("an unknown app was found")
	}
	if _, ok := (apps.Directory{Reads: next}).CachedApp(id); ok {
		t.Fatal("found without a cache")
	}
}

func TestCachedSecretRequiresFreshPositiveEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, next := newCache(t)
		key := app.GenerateSecretKey()
		next.digest, _ = app.DigestOf(key)
		directory := apps.Directory{Reads: m}
		if _, ok := directory.CachedSecretKey(key); ok || next.n("key") != 0 {
			t.Fatal("cold key triggered a lookup")
		}
		if _, err := directory.BySecretKey(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		if a, ok := directory.CachedSecretKey(key); !ok || a.ID() != next.app.ID() {
			t.Fatal("missing cached owner")
		}
		m.ForgetSecretKey(next.digest)
		if _, ok := directory.CachedSecretKey(key); ok {
			t.Fatal("revoked key accepted")
		}
		if _, err := directory.BySecretKey(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		time.Sleep(6 * time.Second)
		if _, ok := directory.CachedSecretKey(key); ok || next.n("key") != 2 {
			t.Fatal("expired key accepted or refreshed")
		}
	})
}
