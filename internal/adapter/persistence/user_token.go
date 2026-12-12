package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/pkg/token"
)

type userTokenPO struct {
	Digest    []byte    `db:"digest,pk"`
	UserID    uuid.UUID `db:"user_id"`
	Purpose   string    `db:"purpose"`
	ExpiresAt time.Time `db:"expires_at"`
}

// UserTokenRepository implements user.TokenRepository.
type UserTokenRepository struct {
	db     *cask.DB
	tokens *cask.Table[userTokenPO]
}

func NewUserTokenRepository(db *cask.DB) *UserTokenRepository {
	return &UserTokenRepository{db: db, tokens: db.Table[userTokenPO]("user_tokens")}
}

func (r *UserTokenRepository) Replace(ctx context.Context, t *user.Token) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := r.tokens.DeleteWhere(ctx, cask.Args{"user_id": t.UserID(), "purpose": string(t.Purpose())}); err != nil {
			return err
		}
		digest := t.Digest()
		return r.tokens.Insert(ctx, &userTokenPO{
			Digest: digest[:], UserID: t.UserID(), Purpose: string(t.Purpose()), ExpiresAt: t.ExpiresAt(),
		})
	})
}

// Take deletes the row as it reads it, so two requests cannot both use a
// token.
func (r *UserTokenRepository) Take(ctx context.Context, digest token.Digest, purpose user.Purpose) (*user.Token, error) {
	po, err := r.db.Get[userTokenPO](ctx, `
		DELETE FROM user_tokens WHERE digest = @digest AND purpose = @purpose RETURNING *`,
		cask.Args{"digest": digest[:], "purpose": string(purpose)})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrInvalidToken
	}
	if err != nil {
		return nil, err
	}
	return user.RestoreToken(token.Digest(po.Digest), po.UserID, user.Purpose(po.Purpose), po.ExpiresAt), nil
}

// DeleteExpired removes tokens that expired before now.
func (r *UserTokenRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM user_tokens WHERE expires_at < @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
