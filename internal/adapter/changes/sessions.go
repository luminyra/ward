package changes

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

// SessionStore is the session.Repository that Sessions watches, with the
// housekeeping that ends sessions too.
type SessionStore interface {
	session.Repository
	// EndExpired ends as session.Expired up to limit sessions whose refresh
	// token expired before now, and returns them.
	EndExpired(ctx context.Context, now time.Time, limit int) ([]*session.Session, error)
}

// Sessions is a session.Repository that raises a session.Ended for every
// session that ends through it, for whatever reason, in the transaction
// that ends it. A sign-on at ward's login page is no app's to know of, and
// raises nothing.
type Sessions struct {
	SessionStore
	unit  Unit
	clock clock.Clock
}

// NewSessions watches repo, whose transactions unit runs.
func NewSessions(repo SessionStore, unit Unit, clk clock.Clock) *Sessions {
	return &Sessions{SessionStore: repo, unit: unit, clock: clk}
}

// UpdateByToken raises the event of a session that fn ended, also when fn
// ends it and reports session.ErrInvalidToken, which the repository keeps.
// The event is raised in the repository's own transaction, so that it is
// kept with the session.
func (r *Sessions) UpdateByToken(ctx context.Context, digest [sha256.Size]byte,
	fn func(context.Context, *session.Session, session.Presented) error) error {
	return r.SessionStore.UpdateByToken(ctx, digest, func(ctx context.Context, s *session.Session, p session.Presented) error {
		return r.telling(ctx, s, func() error { return fn(ctx, s, p) })
	})
}

func (r *Sessions) Update(ctx context.Context, id uuid.UUID, fn func(context.Context, *session.Session) error) error {
	return r.SessionStore.Update(ctx, id, func(ctx context.Context, s *session.Session) error {
		return r.telling(ctx, s, func() error { return fn(ctx, s) })
	})
}

// telling runs change, then raises the event of s if change ended it and
// the repository is to keep the change.
func (r *Sessions) telling(ctx context.Context, s *session.Session, change func() error) error {
	open := s.EndedAt() == nil
	err := change()
	if !open || s.EndedAt() == nil || err != nil && !errors.Is(err, session.ErrInvalidToken) {
		return err
	}
	if raiseErr := r.raise(ctx, s); raiseErr != nil {
		return raiseErr
	}
	return err
}

func (r *Sessions) End(ctx context.Context, userID, id uuid.UUID, now time.Time, reason session.EndReason) (*session.Session, error) {
	var ended *session.Session
	err := r.unit.Tx(ctx, func(ctx context.Context) error {
		var err error
		if ended, err = r.SessionStore.End(ctx, userID, id, now, reason); err != nil {
			return err
		}
		return r.raise(ctx, ended)
	})
	if err != nil {
		return nil, err
	}
	return ended, nil
}

func (r *Sessions) EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndAllOfUser(ctx, userID, keep, now, reason)
	})
}

func (r *Sessions) EndExpired(ctx context.Context, now time.Time, limit int) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndExpired(ctx, now, limit)
	})
}

func (r *Sessions) EndSignOn(ctx context.Context, userID, signOnID uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndSignOn(ctx, userID, signOnID, now, reason)
	})
}

func (r *Sessions) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndAllOfDeleted(ctx, userID, now)
	})
}

func (r *Sessions) endMany(ctx context.Context, end func(context.Context) ([]*session.Session, error)) ([]*session.Session, error) {
	var ended []*session.Session
	err := r.unit.Tx(ctx, func(ctx context.Context) error {
		var err error
		if ended, err = end(ctx); err != nil {
			return err
		}
		return r.raise(ctx, ended...)
	})
	if err != nil {
		return nil, err
	}
	return ended, nil
}

// raise raises the events of the ended sessions together, which the unit
// stages in one publication: publishing locks the queue of each user at
// each app until the transaction ends, and one publication takes those
// locks in one order, so that two transactions do not deadlock.
func (r *Sessions) raise(ctx context.Context, ended ...*session.Session) error {
	ended = slices.DeleteFunc(slices.Clone(ended), (*session.Session).IsSignOn)
	if len(ended) == 0 {
		return nil
	}
	now := r.clock.Now()
	events := make([]writ.Event, len(ended))
	for i, s := range ended {
		events[i] = s.Ended(now)
	}
	return r.unit.Raise(ctx, events...)
}
