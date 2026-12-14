package persistence

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/user"
)

type challengePO struct {
	ID        uuid.UUID  `db:"id,pk"`
	AppID     uuid.UUID  `db:"app_id"`
	UserID    *uuid.UUID `db:"user_id"`
	Purpose   string     `db:"purpose"`
	Kind      string     `db:"kind"`
	Value     string     `db:"value"`
	Key       string     `db:"key"`
	Digest    []byte     `db:"digest"`
	Attempts  int        `db:"attempts"`
	ExpiresAt time.Time  `db:"expires_at"`
}

// ChallengeRepository implements challenge.Repository.
type ChallengeRepository struct {
	db         *cask.DB
	challenges *cask.Table[challengePO]
}

// NewChallengeRepository keeps challenges in db.
func NewChallengeRepository(db *cask.DB) *ChallengeRepository {
	return &ChallengeRepository{db: db, challenges: db.Table[challengePO]("challenges")}
}

func (r *ChallengeRepository) Add(ctx context.Context, c *challenge.Challenge) error {
	digest := c.Digest()
	po := challengePO{
		ID: c.ID(), AppID: c.AppID(), Purpose: string(c.Purpose()), Kind: string(c.To().Kind()), Value: c.To().String(),
		Key: c.To().Key(), Digest: digest[:], Attempts: c.Attempts(), ExpiresAt: c.ExpiresAt(),
	}
	if id := c.UserID(); id != (uuid.UUID{}) {
		po.UserID = &id
	}
	return r.challenges.Insert(ctx, &po)
}

func (r *ChallengeRepository) Find(ctx context.Context, appID, id uuid.UUID) (*challenge.Challenge, error) {
	return r.find(ctx, appID, id)
}

func (r *ChallengeRepository) find(ctx context.Context, appID, id uuid.UUID, opts ...cask.FindOption) (*challenge.Challenge, error) {
	po, err := r.challenges.First(ctx, cask.Args{"id": id, "app_id": appID}, opts...)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, challenge.ErrInvalidCode
	}
	if err != nil {
		return nil, err
	}
	var userID uuid.UUID
	if po.UserID != nil {
		userID = *po.UserID
	}
	return challenge.Restore(po.ID, po.AppID, userID, challenge.Purpose(po.Purpose),
		user.RestoreIdentifier(user.Kind(po.Kind), po.Value), [sha256.Size]byte(po.Digest), po.Attempts, po.ExpiresAt), nil
}

// Use holds the challenge's row while fn runs, so that attempts on one code
// are counted one after another.
func (r *ChallengeRepository) Use(ctx context.Context, appID, id uuid.UUID, fn func(*challenge.Challenge) error) (*challenge.Challenge, error) {
	var (
		used    *challenge.Challenge
		refused error
	)
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		refused = nil
		var err error
		if used, err = r.find(ctx, appID, id, cask.ForUpdate()); err != nil {
			return err
		}
		if refused = fn(used); refused != nil {
			_, err = r.db.Exec(ctx, `UPDATE challenges SET attempts = @attempts WHERE id = @id`,
				cask.Args{"id": id, "attempts": used.Attempts()})
			return err
		}
		return r.challenges.Delete(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	return used, nil
}

// DeleteExpired removes the challenges whose codes no longer work.
func (r *ChallengeRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM challenges WHERE expires_at <= @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
