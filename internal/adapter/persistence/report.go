package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/report"
)

type reportCasePO struct {
	ID        uuid.UUID  `db:"id,pk"`
	AppID     uuid.UUID  `db:"app_id"`
	UserID    uuid.UUID  `db:"user_id"`
	OpenedAt  time.Time  `db:"opened_at"`
	LastAt    time.Time  `db:"last_at"`
	SettledAt *time.Time `db:"settled_at"`
	SettledBy *uuid.UUID `db:"settled_by"`
	Upheld    bool       `db:"upheld"`
	Reason    string     `db:"reason"`
}

func (po reportCasePO) toDomain() *report.Case {
	c := &report.Case{ID: po.ID, AppID: po.AppID, UserID: po.UserID, OpenedAt: po.OpenedAt, LastAt: po.LastAt}
	if po.SettledAt != nil {
		c.Settlement = report.Settlement{At: *po.SettledAt, Upheld: po.Upheld, Reason: po.Reason}
		if po.SettledBy != nil {
			c.Settlement.By = *po.SettledBy
		}
	}
	return c
}

type userReportPO struct {
	ID         uuid.UUID `db:"id,pk"`
	CaseID     uuid.UUID `db:"case_id"`
	ReporterID uuid.UUID `db:"reporter_id"`
	Kind       string    `db:"kind"`
	Note       string    `db:"note"`
	CreatedAt  time.Time `db:"created_at"`
}

// ReportRepository implements report.Repository.
type ReportRepository struct {
	db    *cask.DB
	cases *cask.Table[reportCasePO]
}

// NewReportRepository keeps the reports of users in db.
func NewReportRepository(db *cask.DB) *ReportRepository {
	return &ReportRepository{db: db, cases: db.Table[reportCasePO]("report_cases")}
}

// Add locks the open case, so that it is not settled before the report is in
// it: a case settled meanwhile no longer conflicts, and a new one is opened.
func (r *ReportRepository) Add(ctx context.Context, appID, userID uuid.UUID, e report.Report) (caseID uuid.UUID, duplicate bool, err error) {
	err = r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.db.Get[reportCasePO](ctx, `
			INSERT INTO report_cases (id, app_id, user_id, opened_at, last_at) VALUES (@id, @app, @user, @at, @at)
			ON CONFLICT (app_id, user_id) WHERE settled_at IS NULL DO UPDATE SET last_at = report_cases.last_at
			RETURNING *`,
			cask.Args{"id": uuid.NewV7(), "app": appID, "user": userID, "at": e.At})
		if err != nil {
			return err
		}
		caseID = po.ID
		res, err := r.db.Exec(ctx, `
			INSERT INTO user_reports (id, case_id, reporter_id, kind, note, created_at) VALUES (@id, @case, @reporter, @kind, @note, @at)
			ON CONFLICT (case_id, reporter_id) DO NOTHING`,
			cask.Args{"id": e.ID, "case": po.ID, "reporter": e.ReporterID, "kind": e.Kind, "note": e.Note, "at": e.At})
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if duplicate = n == 0; err != nil || duplicate {
			return err
		}
		_, err = r.db.Exec(ctx, `UPDATE report_cases SET last_at = @at WHERE id = @id AND last_at < @at`, cask.Args{"id": po.ID, "at": e.At})
		return err
	})
	return caseID, duplicate, err
}

func (r *ReportRepository) Get(ctx context.Context, appID, id uuid.UUID) (*report.Case, error) {
	return r.one(ctx, appID, id, "")
}

// one reads a case, with lock at the end of the query.
func (r *ReportRepository) one(ctx context.Context, appID, id uuid.UUID, lock string) (*report.Case, error) {
	po, err := r.db.Get[reportCasePO](ctx, `SELECT * FROM report_cases WHERE id = @id AND app_id = @app`+lock, cask.Args{"id": id, "app": appID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, report.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c := po.toDomain()
	return c, r.count(ctx, []*report.Case{c})
}

func (r *ReportRepository) List(ctx context.Context, appID uuid.UUID, page report.Page) ([]*report.Case, error) {
	pos, err := r.db.List[reportCasePO](ctx, `
		SELECT * FROM report_cases c
		WHERE app_id = @app AND (settled_at IS NOT NULL) = @settled AND (@all OR id < @before) AND (@everyone OR user_id = @user)
			AND (@settled OR EXISTS (SELECT 1 FROM user_reports r WHERE r.case_id = c.id))
		ORDER BY id DESC LIMIT @limit`,
		cask.Args{
			"app": appID, "settled": page.Settled, "all": page.Before == uuid.UUID{}, "before": page.Before,
			"everyone": page.UserID == uuid.UUID{}, "user": page.UserID, "limit": page.Limit,
		})
	if err != nil {
		return nil, err
	}
	cases := make([]*report.Case, len(pos))
	for i, po := range pos {
		cases[i] = po.toDomain()
	}
	return cases, r.count(ctx, cases)
}

type kindCountPO struct {
	CaseID uuid.UUID `db:"case_id"`
	Kind   string    `db:"kind"`
	Count  int64     `db:"reports"`
}

// count gives each of the cases its Kinds.
func (r *ReportRepository) count(ctx context.Context, cases []*report.Case) error {
	if len(cases) == 0 {
		return nil
	}
	ids, byID := make([]uuid.UUID, len(cases)), map[uuid.UUID]*report.Case{}
	for i, c := range cases {
		ids[i], byID[c.ID] = c.ID, c
	}
	counts, err := r.db.List[kindCountPO](ctx, `
		SELECT case_id, kind, count(*) AS reports FROM user_reports WHERE case_id IN (@ids)
		GROUP BY case_id, kind ORDER BY reports DESC, kind`, cask.Args{"ids": ids})
	for _, n := range counts {
		c := byID[n.CaseID]
		c.Kinds = append(c.Kinds, report.KindCount{Kind: n.Kind, Count: n.Count})
	}
	return err
}

func (r *ReportRepository) Reports(ctx context.Context, caseID, before uuid.UUID, limit int) ([]report.Report, error) {
	pos, err := r.db.List[userReportPO](ctx, `
		SELECT * FROM user_reports WHERE case_id = @case AND (@all OR id < @before) ORDER BY id DESC LIMIT @limit`,
		cask.Args{"case": caseID, "all": before == uuid.UUID{}, "before": before, "limit": limit})
	reports := make([]report.Report, len(pos))
	for i, po := range pos {
		reports[i] = report.Report{ID: po.ID, ReporterID: po.ReporterID, Kind: po.Kind, Note: po.Note, At: po.CreatedAt}
	}
	return reports, err
}

func (r *ReportRepository) Settle(ctx context.Context, appID, id uuid.UUID, s report.Settlement) (c *report.Case, changed bool, err error) {
	err = r.db.Tx(ctx, func(ctx context.Context) error {
		if c, err = r.one(ctx, appID, id, ` FOR UPDATE`); err != nil {
			return err
		}
		if changed, err = c.Settle(s); err != nil || !changed {
			return err
		}
		set := cask.Args{"settled_at": s.At, "settled_by": nil, "upheld": s.Upheld, "reason": s.Reason}
		if s.By != (uuid.UUID{}) {
			set["settled_by"] = s.By
		}
		_, err := r.cases.UpdateWhere(ctx, cask.Args{"id": id}, set)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return c, changed, nil
}

// DeleteSettledBefore forgets the cases settled before t, with their
// reports, and returns how many there were.
func (r *ReportRepository) DeleteSettledBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM report_cases WHERE settled_at < @t`, cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
