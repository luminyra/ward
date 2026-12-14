// Package appcache keeps the lookups that identify callers and check
// browser origins in memory for a short while, so that a request costs no
// queries for an app seen moments ago.
package appcache

import (
	"context"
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
	Capacity int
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
	apps, appsErr := memo.New(memo.Config[uuid.UUID, *app.App]{
		Capacity: cfg.Capacity, TTL: cfg.TTL, Jitter: 0.1, CacheMissing: true, LoadTimeout: loadTimeout,
		Loader: one(func(ctx context.Context, id uuid.UUID) (*app.App, error) { return next.AppByID(ctx, id) }),
	})
	keys, keysErr := memo.New(memo.Config[app.Digest, *app.App]{
		Capacity: cfg.Capacity, TTL: cfg.SecretKeyTTL, Jitter: 0.1, CacheMissing: true, LoadTimeout: loadTimeout,
		Loader: one(func(ctx context.Context, digest app.Digest) (*app.App, error) {
			return next.AppBySecretKey(ctx, digest)
		}),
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
	})
	if err := errors.Join(appsErr, keysErr, originsErr); err != nil {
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
func (m *ReadModel) ForgetApp(id uuid.UUID) { m.apps.Delete(id) }

// ForgetOrigins drops every cached origin answer, after a change to an
// app's origins: a preflight's answer depends on every app's.
func (m *ReadModel) ForgetOrigins() { m.origins.Purge() }

// ForgetSecretKey drops the cached app of the key, after its revocation.
func (m *ReadModel) ForgetSecretKey(digest app.Digest) { m.keys.Delete(digest) }

// Close stops the lookups that are running. The ReadModel must not be used
// afterwards.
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

func (m *ReadModel) Close() error {
	return errors.Join(m.apps.Close(), m.keys.Close(), m.origins.Close())
}
