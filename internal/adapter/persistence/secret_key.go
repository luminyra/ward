package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
)

type secretKeyPO struct {
	ID        uuid.UUID  `db:"id,pk"`
	AppID     uuid.UUID  `db:"app_id"`
	Digest    []byte     `db:"digest"`
	Hint      string     `db:"hint"`
	CreatedAt time.Time  `db:"created_at"`
	RevokedAt *time.Time `db:"revoked_at"`
	ReadOnly  bool       `db:"read_only"`
}

func (po secretKeyPO) toDomain() *app.SecretKey {
	return app.RestoreSecretKey(po.ID, po.AppID, app.Digest(po.Digest), po.Hint, po.CreatedAt, po.RevokedAt, po.ReadOnly)
}

// SecretKeyRepository implements app.SecretKeyRepository.
type SecretKeyRepository struct {
	db   *cask.DB
	keys *cask.Table[secretKeyPO]
}

// NewSecretKeyRepository keeps secret keys in db.
func NewSecretKeyRepository(db *cask.DB) *SecretKeyRepository {
	return &SecretKeyRepository{db: db, keys: db.Table[secretKeyPO]("secret_keys")}
}

func (r *SecretKeyRepository) Add(ctx context.Context, k *app.SecretKey) error {
	digest := k.Digest()
	return r.keys.Insert(ctx, &secretKeyPO{
		ID: k.ID(), AppID: k.AppID(), Digest: digest[:], Hint: k.Hint(),
		CreatedAt: k.CreatedAt(), RevokedAt: k.RevokedAt(), ReadOnly: k.ReadOnly(),
	})
}

// Update locks the key row, so concurrent updates apply one after another.
func (r *SecretKeyRepository) Update(ctx context.Context, appID, keyID uuid.UUID, fn func(*app.SecretKey) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.keys.First(ctx, cask.Args{"id": keyID, "app_id": appID}, cask.ForUpdate())
		if errors.Is(err, cask.ErrNotFound) {
			return app.ErrSecretKeyNotFound
		}
		if err != nil {
			return err
		}
		k := po.toDomain()
		if err := fn(k); err != nil {
			return err
		}
		po.RevokedAt = k.RevokedAt()
		return r.keys.Update(ctx, &po, &po.RevokedAt)
	})
}
