package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/token"
)

type linkTokenPO struct {
	Digest    []byte    `db:"digest,pk"`
	UserID    uuid.UUID `db:"user_id"`
	Purpose   string    `db:"purpose"`
	ExpiresAt time.Time `db:"expires_at"`
	NewEmail  string    `db:"new_email"`
}

func (po linkTokenPO) toDomain() *user.LinkToken {
	return user.RestoreLinkToken(token.Digest(po.Digest), po.UserID, user.Purpose(po.Purpose), po.ExpiresAt,
		user.RestoreEmail(po.NewEmail))
}

// LinkTokenRepository implements user.LinkTokenRepository.
type LinkTokenRepository struct {
	db     *cask.DB
	tokens *cask.Table[linkTokenPO]
}

// NewLinkTokenRepository keeps link tokens in db.
func NewLinkTokenRepository(db *cask.DB) *LinkTokenRepository {
	return &LinkTokenRepository{db: db, tokens: db.Table[linkTokenPO]("link_tokens")}
}

func (r *LinkTokenRepository) Replace(ctx context.Context, t *user.LinkToken) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := r.tokens.DeleteWhere(ctx, cask.Args{"user_id": t.UserID(), "purpose": string(t.Purpose())}); err != nil {
			return err
		}
		digest := t.Digest()
		return r.tokens.Insert(ctx, &linkTokenPO{
			Digest: digest[:], UserID: t.UserID(), Purpose: string(t.Purpose()), ExpiresAt: t.ExpiresAt(),
			NewEmail: t.NewEmail().String(),
		})
	})
}

func (r *LinkTokenRepository) Find(ctx context.Context, digest token.Digest, purpose user.Purpose) (*user.LinkToken, error) {
	po, err := r.tokens.First(ctx, cask.Args{"digest": digest[:], "purpose": string(purpose)})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

// Take deletes the row as it reads it, so two requests cannot both use a
// token.
func (r *LinkTokenRepository) Take(ctx context.Context, digest token.Digest, purpose user.Purpose) (*user.LinkToken, error) {
	po, err := r.db.Get[linkTokenPO](ctx, `
		DELETE FROM link_tokens WHERE digest = @digest AND purpose = @purpose RETURNING *`,
		cask.Args{"digest": digest[:], "purpose": string(purpose)})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *LinkTokenRepository) DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.tokens.DeleteWhere(ctx, cask.Args{"user_id": userID})
	return err
}

// DeleteExpired removes tokens that expired before now.
func (r *LinkTokenRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM link_tokens WHERE expires_at < @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
