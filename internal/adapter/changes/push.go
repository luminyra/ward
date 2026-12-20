package changes

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

// Pushes is a session.PushRepository that raises a
// session.PushTokensChanged for every open session whose tokens change
// through it, in the transaction of the change.
type Pushes struct {
	session.PushRepository
	unit  Unit
	clock clock.Clock
}

// NewPushes watches repo, whose transactions unit runs.
func NewPushes(repo session.PushRepository, unit Unit, clk clock.Clock) *Pushes {
	return &Pushes{PushRepository: repo, unit: unit, clock: clk}
}

func (r *Pushes) Put(ctx context.Context, appID uuid.UUID, p session.PushRegistration) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Put(ctx, appID, p)
	})
}

func (r *Pushes) Remove(ctx context.Context, sessionID uuid.UUID, provider session.PushProvider,
	now time.Time) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Remove(ctx, sessionID, provider, now)
	})
}

func (r *Pushes) Drop(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string,
	now time.Time) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Drop(ctx, appID, provider, token, now)
	})
}

// telling runs change and raises the events of the sessions it changed
// together, so that they are staged in one publication.
func (r *Pushes) telling(ctx context.Context,
	change func(context.Context) ([]session.PushChange, error)) ([]session.PushChange, error) {
	var changed []session.PushChange
	err := r.unit.Tx(ctx, func(ctx context.Context) error {
		var err error
		if changed, err = change(ctx); err != nil || len(changed) == 0 {
			return err
		}
		now := r.clock.Now()
		events := make([]writ.Event, len(changed))
		for i, c := range changed {
			events[i] = c.Event(now)
		}
		return r.unit.Raise(ctx, events...)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}
