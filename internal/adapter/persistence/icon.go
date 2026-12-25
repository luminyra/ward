package persistence

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
)

type iconPO struct {
	AppID  uuid.UUID `db:"app_id,pk"`
	Size   int       `db:"size,pk"`
	Digest string    `db:"digest"`
	Image  []byte    `db:"image"`
}

// IconRepository implements app.IconRepository.
type IconRepository struct {
	icons *cask.Table[iconPO]
}

// NewIconRepository keeps apps' icons in db.
func NewIconRepository(db *cask.DB) *IconRepository {
	return &IconRepository{icons: db.Table[iconPO]("app_icons")}
}

func (r *IconRepository) Put(ctx context.Context, appID uuid.UUID, icon app.Icon) error {
	for _, size := range app.IconSizes {
		if err := r.icons.Upsert(ctx, &iconPO{AppID: appID, Size: size, Digest: icon.Digest(), Image: icon.Image(size)}); err != nil {
			return err
		}
	}
	return nil
}

func (r *IconRepository) Delete(ctx context.Context, appID uuid.UUID) error {
	_, err := r.icons.DeleteWhere(ctx, cask.Args{"app_id": appID})
	return err
}

func (r *IconRepository) Image(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error) {
	po, err := r.icons.First(ctx, cask.Args{"app_id": appID, "size": size, "digest": digest})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, app.ErrNoIcon
	}
	return po.Image, err
}
