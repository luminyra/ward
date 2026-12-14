package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/passkey"
)

type passkeyPO struct {
	ID           uuid.UUID  `db:"id,pk"`
	UserID       uuid.UUID  `db:"user_id"`
	RPID         string     `db:"rp_id"`
	CredentialID []byte     `db:"credential_id"`
	PublicKey    []byte     `db:"public_key"`
	SignCount    int64      `db:"sign_count"`
	Name         string     `db:"name"`
	CreatedAt    time.Time  `db:"created_at"`
	LastUsedAt   *time.Time `db:"last_used_at"`
}

func (po passkeyPO) toDomain() *passkey.Passkey {
	return passkey.Restore(po.ID, po.UserID, po.RPID, po.CredentialID, po.PublicKey,
		uint32(po.SignCount), po.Name, po.CreatedAt, po.LastUsedAt) //nolint:gosec // Stored from a uint32.
}

// PasskeyRepository implements passkey.Repository.
type PasskeyRepository struct {
	db       *cask.DB
	passkeys *cask.Table[passkeyPO]
}

// NewPasskeyRepository keeps passkeys in db.
func NewPasskeyRepository(db *cask.DB) *PasskeyRepository {
	return &PasskeyRepository{db: db, passkeys: db.Table[passkeyPO]("passkeys")}
}

func (r *PasskeyRepository) Add(ctx context.Context, p *passkey.Passkey) error {
	err := r.passkeys.Insert(ctx, &passkeyPO{
		ID: p.ID(), UserID: p.UserID(), RPID: p.RPID(), CredentialID: p.CredentialID(), PublicKey: p.PublicKey(),
		SignCount: int64(p.SignCount()), Name: p.Name(), CreatedAt: p.CreatedAt(), LastUsedAt: p.LastUsedAt(),
	})
	if errors.Is(err, cask.ErrConflict) {
		return passkey.ErrExists
	}
	return err
}

func (r *PasskeyRepository) Find(ctx context.Context, rpID string, credentialID []byte) (*passkey.Passkey, error) {
	po, err := r.passkeys.First(ctx, cask.Args{"rp_id": rpID, "credential_id": credentialID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, passkey.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *PasskeyRepository) OfUser(ctx context.Context, userID uuid.UUID) ([]*passkey.Passkey, error) {
	pos, err := r.passkeys.Find(ctx, cask.Args{"user_id": userID}, cask.Order("created_at,id", "created_at", "id"))
	if err != nil {
		return nil, err
	}
	found := make([]*passkey.Passkey, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain()
	}
	return found, nil
}

func (r *PasskeyRepository) Used(ctx context.Context, p *passkey.Passkey) error {
	_, err := r.db.Exec(ctx, `UPDATE passkeys SET sign_count = @count, last_used_at = @used WHERE id = @id`,
		cask.Args{"id": p.ID(), "count": int64(p.SignCount()), "used": p.LastUsedAt()})
	return err
}

func (r *PasskeyRepository) Delete(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.passkeys.DeleteWhere(ctx, cask.Args{"id": id, "user_id": userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return passkey.ErrNotFound
	}
	return nil
}

func (r *PasskeyRepository) DeleteAllOfUser(ctx context.Context, userID uuid.UUID) (int64, error) {
	return r.passkeys.DeleteWhere(ctx, cask.Args{"user_id": userID})
}

type passkeyChallengePO struct {
	ID        uuid.UUID `db:"id,pk"`
	AppID     uuid.UUID `db:"app_id"`
	UserID    uuid.UUID `db:"user_id"`
	SessionID uuid.UUID `db:"session_id"`
	Value     []byte    `db:"value"`
	ExpiresAt time.Time `db:"expires_at"`
}

// PasskeyChallengeRepository implements passkey.ChallengeRepository.
type PasskeyChallengeRepository struct {
	db         *cask.DB
	challenges *cask.Table[passkeyChallengePO]
}

// NewPasskeyChallengeRepository keeps the challenges that wait in db.
func NewPasskeyChallengeRepository(db *cask.DB) *PasskeyChallengeRepository {
	return &PasskeyChallengeRepository{db: db, challenges: db.Table[passkeyChallengePO]("passkey_challenges")}
}

func (r *PasskeyChallengeRepository) Add(ctx context.Context, c *passkey.Challenge) error {
	return r.challenges.Insert(ctx, &passkeyChallengePO{
		ID: c.ID(), AppID: c.AppID(), UserID: c.UserID(), SessionID: c.SessionID(), Value: c.Value(), ExpiresAt: c.ExpiresAt(),
	})
}

func (r *PasskeyChallengeRepository) Take(ctx context.Context, appID, id uuid.UUID) (*passkey.Challenge, error) {
	po, err := r.db.Get[passkeyChallengePO](ctx, `
		DELETE FROM passkey_challenges WHERE id = @id AND app_id = @app
		RETURNING id, app_id, user_id, session_id, value, expires_at`, cask.Args{"id": id, "app": appID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, passkey.ErrNoChallenge
	}
	if err != nil {
		return nil, err
	}
	return passkey.RestoreChallenge(po.ID, po.AppID, po.UserID, po.SessionID, po.Value, po.ExpiresAt), nil
}

// DeleteExpired removes the challenges nothing answered in time.
func (r *PasskeyChallengeRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM passkey_challenges WHERE expires_at <= @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
