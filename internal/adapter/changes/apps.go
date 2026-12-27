package changes

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// Apps is an app.Repository that raises an app.Deleted for every app deleted
// through it.
type Apps struct {
	app.Repository
	unit  Unit
	clock clock.Clock
}

// NewApps watches repo, whose transactions unit runs.
func NewApps(repo app.Repository, unit Unit, clk clock.Clock) *Apps {
	return &Apps{Repository: repo, unit: unit, clock: clk}
}

// Delete deletes the app and then raises its event, so that nothing is staged
// for the app's own webhooks, which are gone by then.
func (r *Apps) Delete(ctx context.Context, id uuid.UUID, confirm func(*app.App) error) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Delete(ctx, id, confirm); err != nil {
			return err
		}
		return r.unit.Raise(ctx, app.NewDeleted(id, r.clock.Now()))
	})
}
