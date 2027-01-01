package changes

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/report"
)

// Reports is a report.Repository that raises a report.Created for every
// report stored through it, and a report.Settled for every case settled.
type Reports struct {
	report.Repository
	unit Unit
}

// NewReports watches repo, whose transactions unit runs.
func NewReports(repo report.Repository, unit Unit) *Reports {
	return &Reports{Repository: repo, unit: unit}
}

func (r *Reports) Add(ctx context.Context, appID, userID uuid.UUID, e report.Report) (caseID uuid.UUID, duplicate bool, err error) {
	err = r.unit.Tx(ctx, func(ctx context.Context) error {
		if caseID, duplicate, err = r.Repository.Add(ctx, appID, userID, e); err != nil || duplicate {
			return err
		}
		return r.unit.Raise(ctx, report.NewCreated(caseID, appID, userID, e))
	})
	return caseID, duplicate, err
}

func (r *Reports) Settle(ctx context.Context, appID, id uuid.UUID, s report.Settlement) (c *report.Case, changed bool, err error) {
	err = r.unit.Tx(ctx, func(ctx context.Context) error {
		if c, changed, err = r.Repository.Settle(ctx, appID, id, s); err != nil || !changed {
			return err
		}
		return r.unit.Raise(ctx, c.Settled())
	})
	return c, changed, err
}
