// Package reports takes what the users of an app report of one another, from
// the app's backend, and lets the operator look at it and settle it.
package reports

import (
	"context"
	"sync"
	"uuid"

	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
	"github.com/luminyra/writ"
)

// Apps finds the app a call is for.
type Apps interface {
	// Get fails with app.ErrNotFound for an unknown app.
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
}

// Users finds those a report is of and by.
type Users interface {
	// ByID returns the users with the IDs, without those there are none of.
	ByID(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*user.User, error)
}

// Service takes and settles reports. All fields but Layers are required.
type Service struct {
	Apps    Apps
	Users   Users
	Reports report.Repository
	Tx      usecase.Transactor
	Clock   clock.Clock
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

type commands struct {
	reportUser writ.Command[ReportUser, Reported]
	settleCase writ.Command[SettleCase, Case]
}

// commands builds the commands on first use, once the fields are set.
func (s *Service) commands() *commands {
	s.once.Do(func() {
		layers := usecase.Chain(s.Layers, s.Tx)
		s.cmd = commands{
			reportUser: writ.NewCommand("reports.ReportUser", reportUser{s}, layers...),
			settleCase: writ.NewCommand("reports.SettleCase", settleCase{s}, layers...),
		}
	})
	return &s.cmd
}

// Case is a case with who it is about, as they are now.
type Case struct {
	*report.Case
	User *user.User
}

// Report is a report with who made it.
type Report struct {
	report.Report
	Reporter *user.User
}

// Report takes a report from the backend of an app. It fails with
// user.ErrNotFound if the app does not have both users.
func (s *Service) Report(ctx context.Context, c ReportUser) (Reported, error) {
	return s.commands().reportUser.Handle(ctx, c)
}

// Settle closes a case, and fails with report.ErrNotFound if the app has none
// of the ID, and with report.ErrSettled if it was closed the other way.
func (s *Service) Settle(ctx context.Context, c SettleCase) (Case, error) {
	return s.commands().settleCase.Handle(ctx, c)
}

// Query selects a page of an app's cases.
type Query struct {
	AppID uuid.UUID
	// Settled selects the settled cases instead of the open ones.
	Settled bool
	// UserID, unless zero, selects those of the user.
	UserID uuid.UUID
	// Before is the last case of the previous page, or zero.
	Before uuid.UUID
	// Size is as page.Fetch has it.
	Size int
}

// List returns a page of the cases of an app, the latest opened first, and the
// Before of the next page, which is zero on the last. It fails with
// app.ErrNotFound for an unknown app.
func (s *Service) List(ctx context.Context, q Query) ([]Case, uuid.UUID, error) {
	if _, err := s.Apps.Get(ctx, q.AppID); err != nil {
		return nil, uuid.UUID{}, err
	}
	cases, next, err := page.Fetch(q.Size, func(c *report.Case) uuid.UUID { return c.ID }, func(limit int) ([]*report.Case, error) {
		return s.Reports.List(ctx, q.AppID, report.Page{Before: q.Before, Limit: limit, Settled: q.Settled, UserID: q.UserID})
	})
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	out, err := s.withUsers(ctx, cases...)
	return out, next, err
}

// Get returns the case of the app, or report.ErrNotFound.
func (s *Service) Get(ctx context.Context, appID, id uuid.UUID) (Case, error) {
	c, err := s.Reports.Get(ctx, appID, id)
	if err != nil {
		return Case{}, err
	}
	return s.withUser(ctx, c)
}

// ReportsOf returns a page of the reports of a case, the latest first, and the
// before of the next page, which is zero on the last.
func (s *Service) ReportsOf(ctx context.Context, appID, id, before uuid.UUID, size int) ([]Report, uuid.UUID, error) {
	c, err := s.Reports.Get(ctx, appID, id)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	all, next, err := page.Fetch(size, func(r report.Report) uuid.UUID { return r.ID }, func(limit int) ([]report.Report, error) {
		return s.Reports.Reports(ctx, c.ID, before, limit)
	})
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	ids := make([]uuid.UUID, len(all))
	for i, r := range all {
		ids[i] = r.ReporterID
	}
	people, err := s.Users.ByID(ctx, ids)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	out := make([]Report, 0, len(all))
	for _, r := range all {
		// A report goes with who made it, who may have gone just now.
		if u := people[r.ReporterID]; u != nil {
			out = append(out, Report{r, u})
		}
	}
	return out, next, nil
}

// withUsers adds who the cases are about. A case goes with its user, who may
// have gone just now.
func (s *Service) withUsers(ctx context.Context, cases ...*report.Case) ([]Case, error) {
	ids := make([]uuid.UUID, len(cases))
	for i, c := range cases {
		ids[i] = c.UserID
	}
	people, err := s.Users.ByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Case, 0, len(cases))
	for _, c := range cases {
		if u := people[c.UserID]; u != nil {
			out = append(out, Case{c, u})
		}
	}
	return out, nil
}

func (s *Service) withUser(ctx context.Context, c *report.Case) (Case, error) {
	out, err := s.withUsers(ctx, c)
	if err != nil {
		return Case{}, err
	}
	if len(out) == 0 {
		return Case{}, report.ErrNotFound
	}
	return out[0], nil
}
