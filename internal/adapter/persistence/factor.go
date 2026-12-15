package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/session"
)

type totpPO struct {
	UserID      uuid.UUID  `db:"user_id,pk"`
	Secret      []byte     `db:"secret"`
	ConfirmedAt *time.Time `db:"confirmed_at"`
	LastStep    int64      `db:"last_step"`
	CreatedAt   time.Time  `db:"created_at"`
}

// FactorRepository implements factor.Repository, keeping authenticator
// secrets sealed.
type FactorRepository struct {
	db    *cask.DB
	totps *cask.Table[totpPO]
	box   *safe.Keyring
}

// NewFactorRepository keeps factors in db, their secrets sealed with box,
// bound to their user's ID. Without a box, authenticators can be neither
// stored nor read, though they can be removed.
func NewFactorRepository(db *cask.DB, box *safe.Keyring) *FactorRepository {
	return &FactorRepository{db: db, totps: db.Table[totpPO]("totp_factors"), box: box}
}

func (r *FactorRepository) TOTP(ctx context.Context, userID uuid.UUID) (*factor.TOTP, error) {
	return r.totp(ctx, userID)
}

func (r *FactorRepository) totp(ctx context.Context, userID uuid.UUID, opts ...cask.FindOption) (*factor.TOTP, error) {
	po, err := r.totps.First(ctx, cask.Args{"user_id": userID}, opts...)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, factor.ErrNotEnrolled
	}
	if err != nil {
		return nil, err
	}
	if r.box == nil {
		return nil, factor.ErrUnavailable
	}
	secret, err := r.box.Open(po.Secret, userID[:])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", factor.ErrUnavailable, err)
	}
	return factor.RestoreTOTP(po.UserID, secret, po.ConfirmedAt, po.LastStep, po.CreatedAt), nil
}

// Enrolled reports whether the user has a confirmed authenticator. It reads
// no secret, so it works without a key.
func (r *FactorRepository) Enrolled(ctx context.Context, userID uuid.UUID) (bool, error) {
	po, err := r.totps.First(ctx, cask.Args{"user_id": userID})
	if errors.Is(err, cask.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return po.ConfirmedAt != nil, nil
}

func (r *FactorRepository) PutTOTP(ctx context.Context, t *factor.TOTP) error {
	if r.box == nil {
		return factor.ErrUnavailable
	}
	id := t.UserID()
	return r.totps.Upsert(ctx, &totpPO{
		UserID: id, Secret: r.box.Seal(t.Secret(), id[:]), ConfirmedAt: t.ConfirmedAt(), LastStep: t.LastStep(), CreatedAt: t.CreatedAt(),
	})
}

func (r *FactorRepository) UpdateTOTP(ctx context.Context, userID uuid.UUID, fn func(*factor.TOTP) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		t, err := r.totp(ctx, userID, cask.ForUpdate())
		if err != nil {
			return err
		}
		if err := fn(t); err != nil {
			return err
		}
		return r.PutTOTP(ctx, t)
	})
}

func (r *FactorRepository) PutRecoveryCodes(ctx context.Context, userID uuid.UUID, digests []factor.Digest) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := r.db.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = @user`, cask.Args{"user": userID}); err != nil {
			return err
		}
		for _, d := range digests {
			_, err := r.db.Exec(ctx, `INSERT INTO recovery_codes (user_id, digest) VALUES (@user, @digest)`,
				cask.Args{"user": userID, "digest": d[:]})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *FactorRepository) UseRecoveryCode(ctx context.Context, userID uuid.UUID, digest factor.Digest) (int, error) {
	var left int
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		res, err := r.db.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = @user AND digest = @digest`,
			cask.Args{"user": userID, "digest": digest[:]})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(factor.ErrInvalidCode, err)
		}
		left, err = r.RecoveryCodesLeft(ctx, userID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return left, nil
}

func (r *FactorRepository) RecoveryCodesLeft(ctx context.Context, userID uuid.UUID) (int, error) {
	return r.db.Get[int](ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = @user`, cask.Args{"user": userID})
}

func (r *FactorRepository) Remove(ctx context.Context, userID uuid.UUID) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := r.db.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = @user`, cask.Args{"user": userID}); err != nil {
			return err
		}
		err := r.totps.Delete(ctx, userID)
		if errors.Is(err, cask.ErrNotFound) {
			return factor.ErrNotEnrolled
		}
		return err
	})
}

type pendingPO struct {
	ID          uuid.UUID `db:"id,pk"`
	AppID       uuid.UUID `db:"app_id"`
	UserID      uuid.UUID `db:"user_id"`
	Password    []byte    `db:"password"`
	DeviceID    string    `db:"device_id"`
	Platform    string    `db:"platform"`
	DeviceName  string    `db:"device_name"`
	DeviceModel string    `db:"device_model"`
	AppVersion  string    `db:"app_version"`
	Tries       int       `db:"tries"`
	ExpiresAt   time.Time `db:"expires_at"`
}

// PendingRepository implements factor.PendingRepository.
type PendingRepository struct {
	db      *cask.DB
	pending *cask.Table[pendingPO]
}

// NewPendingRepository keeps waiting sign-ins in db.
func NewPendingRepository(db *cask.DB) *PendingRepository {
	return &PendingRepository{db: db, pending: db.Table[pendingPO]("pending_sign_ins")}
}

func (r *PendingRepository) Add(ctx context.Context, p *factor.Pending) error {
	password, device := p.Password(), p.Device()
	return r.pending.Insert(ctx, &pendingPO{
		ID: p.ID(), AppID: p.AppID(), UserID: p.UserID(), Password: password[:], DeviceID: device.ID,
		Platform: string(device.Platform), DeviceName: device.Name, DeviceModel: device.Model, AppVersion: device.AppVersion,
		Tries: p.Tries(), ExpiresAt: p.ExpiresAt(),
	})
}

func (r *PendingRepository) Find(ctx context.Context, appID, id uuid.UUID) (*factor.Pending, error) {
	return r.find(ctx, appID, id)
}

func (r *PendingRepository) find(ctx context.Context, appID, id uuid.UUID, opts ...cask.FindOption) (*factor.Pending, error) {
	po, err := r.pending.First(ctx, cask.Args{"id": id, "app_id": appID}, opts...)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, factor.ErrNoPending
	}
	if err != nil {
		return nil, err
	}
	device := session.Device{
		ID: po.DeviceID, Platform: session.Platform(po.Platform), Name: po.DeviceName, Model: po.DeviceModel, AppVersion: po.AppVersion,
	}
	return factor.RestorePending(po.ID, po.AppID, po.UserID, factor.Digest(po.Password), device, po.Tries, po.ExpiresAt), nil
}

// Use holds the sign-in's row while fn runs, so that tries are counted one
// after another.
func (r *PendingRepository) Use(ctx context.Context, appID, id uuid.UUID, fn func(context.Context, *factor.Pending) error) (*factor.Pending, error) {
	var (
		used    *factor.Pending
		refused error
	)
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		refused = nil
		var err error
		if used, err = r.find(ctx, appID, id, cask.ForUpdate()); err != nil {
			return err
		}
		if refused = fn(ctx, used); refused != nil {
			_, err = r.db.Exec(ctx, `UPDATE pending_sign_ins SET tries = @tries WHERE id = @id`,
				cask.Args{"id": id, "tries": used.Tries()})
			return err
		}
		return r.pending.Delete(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	return used, nil
}

func (r *PendingRepository) DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `DELETE FROM pending_sign_ins WHERE user_id = @user`, cask.Args{"user": userID})
	return err
}

// DeleteExpired removes the sign-ins that waited too long.
func (r *PendingRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM pending_sign_ins WHERE expires_at <= @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
