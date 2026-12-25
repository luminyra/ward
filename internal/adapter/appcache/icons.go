package appcache

import (
	"context"
	"uuid"

	"github.com/luminyra/memo"
	"github.com/luminyra/ward/internal/domain/app"
)

// iconBytes bounds the images that Icons keeps.
const iconBytes = 16 << 20

type iconKey struct {
	app    uuid.UUID
	digest string
	size   int
}

// Icons keeps the images of icons that were lately asked for, so that anyone
// may read them without a query each. Nothing is ever stale, as another icon has
// another digest, but Image may find an image for a while after its icon is
// gone; Stored does not.
type Icons struct {
	next   app.IconRepository
	images *memo.Cache[iconKey, []byte]
}

// NewIcons caches next. Close it to stop its loads.
func NewIcons(next app.IconRepository) (*Icons, error) {
	images, err := memo.New(memo.Config[iconKey, []byte]{
		MaxCost: iconBytes, Weigher: func(_ iconKey, image []byte) int64 { return int64(len(image)) }, LoadTimeout: loadTimeout,
		Loader: func(ctx context.Context, keys []iconKey) (map[iconKey][]byte, error) {
			found := make(map[iconKey][]byte, len(keys))
			for _, k := range keys {
				image, err := next.Image(ctx, k.app, k.digest, k.size)
				if err != nil {
					return nil, err
				}
				found[k] = image
			}
			return found, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return &Icons{next: next, images: images}, nil
}

// Image returns the app's icon with the digest, in one of app.IconSizes. It
// fails with app.ErrNoIcon when there is none. Do not change the image.
func (i *Icons) Image(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error) {
	image, ok, err := i.images.Get(ctx, iconKey{appID, digest, size})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, app.ErrNoIcon
	}
	return image, nil
}

// Stored is Image without the cache, for an icon that the app may not have
// anymore.
func (i *Icons) Stored(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error) {
	return i.next.Image(ctx, appID, digest, size)
}

// Stats is the cache's, for metrics.
func (i *Icons) Stats() memo.Stats { return i.images.Stats() }

// Len is how many images are kept.
func (i *Icons) Len() int { return i.images.Len() }

// Cost is how many bytes they have.
func (i *Icons) Cost() int64 { return i.images.Cost() }

// Close stops the lookups that are running.
func (i *Icons) Close() error { return i.images.Close() }
