package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// ReadModel reads apps and keys. Lookups that find nothing return
// app.ErrNotFound.
type ReadModel interface {
	AppByID(ctx context.Context, id uuid.UUID) (*app.App, error)
	// AppBySecretKey ignores revoked keys.
	AppBySecretKey(ctx context.Context, digest app.Digest) (*app.App, error)
	// AllApps lists apps oldest first.
	AllApps(ctx context.Context) ([]*app.App, error)
	// SecretKeysOfApp lists keys oldest first, revoked ones included.
	SecretKeysOfApp(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error)
	// OriginAllowed reports whether the app lists origin, or whether any
	// app does when id is the zero UUID.
	OriginAllowed(ctx context.Context, id uuid.UUID, origin app.Origin) (bool, error)
}

// Directory answers what every request asks: which app calls, and whether a
// browser's origin is one of an app's. Its reads are the ones to cache.
type Directory struct {
	Reads ReadModel
}

// App fails with app.ErrNotFound for an unknown app.
func (d Directory) App(ctx context.Context, id uuid.UUID) (*app.App, error) {
	return d.Reads.AppByID(ctx, id)
}

// CachedApp is an app whose lookup costs no query. Misses and expired entries
// must pass the lookup limit.
func (d Directory) CachedApp(id uuid.UUID) (*app.App, bool) {
	cache, ok := d.Reads.(interface {
		CachedApp(uuid.UUID) (*app.App, bool)
	})
	if !ok {
		return nil, false
	}
	return cache.CachedApp(id)
}

// CachedSecretKey lets known backends authenticate without spending a
// database lookup. Misses and expired entries must pass the lookup limit.
func (d Directory) CachedSecretKey(secret string) (*app.App, bool) {
	digest, err := app.DigestOf(secret)
	if err != nil {
		return nil, false
	}
	return d.cachedKey(digest)
}

func (d Directory) cachedKey(digest app.Digest) (*app.App, bool) {
	cache, ok := d.Reads.(interface {
		CachedSecretKey(app.Digest) (*app.App, bool)
	})
	if !ok {
		return nil, false
	}
	return cache.CachedSecretKey(digest)
}

// BySecretKey returns the app that owns an active full key. It treats a
// malformed or revoked key, and one that only reads, as unknown.
func (d Directory) BySecretKey(ctx context.Context, secret string) (*app.App, error) {
	digest, err := app.DigestOf(secret)
	if err != nil {
		return nil, app.ErrNotFound
	}
	return d.Reads.AppBySecretKey(ctx, digest)
}

// CachedReadOnlyKey is CachedSecretKey for a key that only reads, which is
// unknown to CachedSecretKey.
func (d Directory) CachedReadOnlyKey(secret string) (*app.App, bool) {
	digest, err := app.ReadOnlyDigestOf(secret)
	if err != nil {
		return nil, false
	}
	return d.cachedKey(digest)
}

// ByReadOnlyKey is BySecretKey for a key that only reads, which is unknown to
// BySecretKey: whoever asks for it has to hold its bearer to reading.
func (d Directory) ByReadOnlyKey(ctx context.Context, secret string) (*app.App, error) {
	digest, err := app.ReadOnlyDigestOf(secret)
	if err != nil {
		return nil, app.ErrNotFound
	}
	return d.Reads.AppBySecretKey(ctx, digest)
}

// OriginAllowed reports whether the app allows a browser's Origin header.
// With the zero id it asks whether any app does, which is all a CORS
// preflight can tell. Browsers send origins already normalized, so any
// other spelling is refused without a lookup.
func (d Directory) OriginAllowed(ctx context.Context, id uuid.UUID, origin string) (bool, error) {
	parsed, err := app.ParseOrigin(origin)
	if err != nil || string(parsed) != origin {
		return false, nil //nolint:nilerr // a malformed origin is simply not allowed
	}
	return d.Reads.OriginAllowed(ctx, id, parsed)
}
