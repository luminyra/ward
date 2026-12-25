// Package appcache keeps the lookups that identify callers and check
// browser origins in memory for a short while, so that a request costs no
// queries for an app seen moments ago.
package appcache

import (
	"context"
	"encoding/hex"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/memo"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
)

// Config sizes the caches and says how long their entries last.
type Config struct {
	// TTL is how long an app, or an origin's answer, is reused. A change
	// made by another ward instance shows here after at most this long.
	TTL time.Duration
	// SecretKeyTTL is how long the app of a secret key is reused. It is
	// shorter, as it bounds how long another instance accepts a revoked
	// key.
	SecretKeyTTL time.Duration
	// Capacity bounds the entries of each cache, answers that nothing was
	// found included, so that lookups of random IDs cannot fill memory.
	Capacity            int
	Apps, Keys, Origins memo.Broadcaster
	OnError             func(string, []string, error)
}

// loadTimeout bounds each lookup, which runs detached from the request
// that started it, as other requests may wait for it too.
const loadTimeout = 5 * time.Second

type originKey struct {
	app    uuid.UUID
	origin app.Origin
}

// ReadModel is a apps.ReadModel that caches AppByID, AppBySecretKey and
// OriginAllowed, what is found and what is not, and passes the operator's
// listings through. Changes made in this process take effect at once
// through ForgetApp, ForgetOrigins and ForgetSecretKey.
type ReadModel struct {
	apps.ReadModel
	apps    *memo.Cache[uuid.UUID, *app.App]
	keys    *memo.Cache[app.Digest, *app.App]
	origins *memo.Cache[originKey, bool]
}

// New returns a ReadModel that caches next. Close it to stop its loads.
func New(next apps.ReadModel, cfg Config) (*ReadModel, error) {
	// A zero digest is reserved for changes affecting all app snapshots.
	if cfg.Keys != nil {
		cfg.Keys = purgeOn{cfg.Keys, hex.EncodeToString(make([]byte, len(app.Digest{})))}
	}
	if cfg.Origins != nil {
		cfg.Origins = purgeOn{cfg.Origins, ""}
	}
	apps, appsErr := memo.New(memo.Config[uuid.UUID, *app.App]{
		Capacity: cfg.Capacity, TTL: cfg.TTL, Jitter: 0.1, CacheMissing: true, LoadTimeout: loadTimeout,
		Loader:      one(func(ctx context.Context, id uuid.UUID) (*app.App, error) { return next.AppByID(ctx, id) }),
		Distributed: distributed[uuid.UUID, *app.App](cfg.Apps, cfg.OnError, func(k uuid.UUID) string { return k.String() }),
	})
	keys, keysErr := memo.New(memo.Config[app.Digest, *app.App]{
		Capacity: cfg.Capacity, TTL: cfg.SecretKeyTTL, Jitter: 0.1, CacheMissing: true, LoadTimeout: loadTimeout,
		Loader: one(func(ctx context.Context, digest app.Digest) (*app.App, error) {
			return next.AppBySecretKey(ctx, digest)
		}),
		Distributed: distributed[app.Digest, *app.App](cfg.Keys, cfg.OnError, func(k app.Digest) string { return hex.EncodeToString(k[:]) }),
	})
	origins, originsErr := memo.New(memo.Config[originKey, bool]{
		Capacity: cfg.Capacity, TTL: cfg.TTL, Jitter: 0.1, LoadTimeout: loadTimeout,
		Loader: func(ctx context.Context, keys []originKey) (map[originKey]bool, error) {
			found := make(map[originKey]bool, len(keys))
			for _, k := range keys {
				ok, err := next.OriginAllowed(ctx, k.app, k.origin)
				if err != nil {
					return nil, err
				}
				found[k] = ok
			}
			return found, nil
		},
		Distributed: distributed[originKey, bool](cfg.Origins, cfg.OnError, func(k originKey) string { return k.app.String() + "/" + string(k.origin) }),
	})
	if err := errors.Join(appsErr, keysErr, originsErr); err != nil {
		if apps != nil {
			apps.Close()
		}
		if keys != nil {
			keys.Close()
		}
		if origins != nil {
			origins.Close()
		}
		return nil, err
	}
	return &ReadModel{ReadModel: next, apps: apps, keys: keys, origins: origins}, nil
}

// one turns a lookup of one key into a memo.Loader, which leaves out the
// keys that app.ErrNotFound reports, so that they are cached as missing.
func one[K comparable](get func(context.Context, K) (*app.App, error)) memo.Loader[K, *app.App] {
	return func(ctx context.Context, keys []K) (map[K]*app.App, error) {
		found := make(map[K]*app.App, len(keys))
		for _, k := range keys {
			a, err := get(ctx, k)
			if errors.Is(err, app.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			found[k] = a
		}
		return found, nil
	}
}

func (m *ReadModel) AppByID(ctx context.Context, id uuid.UUID) (*app.App, error) {
	return found(m.apps.Get(ctx, id))
}

// CachedApp returns only live positive entries without starting a load.
func (m *ReadModel) CachedApp(id uuid.UUID) (*app.App, bool) {
	return m.apps.Peek(id)
}

// CachedSecretKey returns only live positive entries without starting a load.
func (m *ReadModel) CachedSecretKey(digest app.Digest) (*app.App, bool) {
	return m.keys.Peek(digest)
}

func (m *ReadModel) AppBySecretKey(ctx context.Context, digest app.Digest) (*app.App, error) {
	return found(m.keys.Get(ctx, digest))
}

func found(a *app.App, ok bool, err error) (*app.App, error) {
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, app.ErrNotFound
	}
	return a, nil
}

func (m *ReadModel) OriginAllowed(ctx context.Context, id uuid.UUID, origin app.Origin) (bool, error) {
	allowed, _, err := m.origins.Get(ctx, originKey{app: id, origin: origin})
	return allowed, err
}

// ForgetApp drops what is cached of the app, after a change to it.
func (m *ReadModel) ForgetApp(id uuid.UUID) {
	_ = m.apps.Invalidate(context.Background(), id)
	// Secret-key lookups cache whole app snapshots too.
	m.keys.Purge()
	_ = m.keys.Invalidate(context.Background(), app.Digest{})
}

// ForgetOrigins drops every cached origin answer, after a change to an
// app's origins: a preflight's answer depends on every app's.
func (m *ReadModel) ForgetOrigins() {
	m.origins.Purge()
	_ = m.origins.Invalidate(context.Background(), originKey{})
}

// ForgetSecretKey drops the cached app of the key, after its revocation.
func (m *ReadModel) ForgetSecretKey(digest app.Digest) {
	_ = m.keys.Invalidate(context.Background(), digest)
}

// Cache is what Caches reports of each cache, as a memo.Cache has it.
type Cache interface {
	Stats() memo.Stats
	Len() int
	Cost() int64
}

// Caches returns the caches of apps by ID, apps by secret key and allowed
// origins, for metrics.
func (m *ReadModel) Caches() (apps, keys, origins Cache) {
	return m.apps, m.keys, m.origins
}

// Close stops the lookups that are running. The ReadModel must not be used
// afterwards.
func (m *ReadModel) Close() error {
	return errors.Join(m.apps.Close(), m.keys.Close(), m.origins.Close())
}

// purgeOn maps cache-wide messages to memo's reset callback. All origin
// answers must go together because preflight requests have no app ID.
type purgeOn struct {
	memo.Broadcaster
	all string
}

func (b purgeOn) Subscribe(fn func([]string), reset func()) (func() error, error) {
	return b.Broadcaster.Subscribe(func(keys []string) {
		for _, k := range keys {
			if b.all == "" || k == b.all {
				reset()
				return
			}
		}
		fn(keys)
	}, reset)
}

// distributed shares a cache's invalidations through b, or keeps the cache
// local when b is nil.
func distributed[K comparable, V any](b memo.Broadcaster, onError func(string, []string, error), key func(K) string) *memo.DistributedConfig[K, V] {
	if b == nil {
		return nil
	}
	return &memo.DistributedConfig[K, V]{Broadcaster: b, OnError: onError, Codec: memo.Codec[K, V]{Key: key}}
}
