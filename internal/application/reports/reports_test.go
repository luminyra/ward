package reports_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

var now = time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)

// world is an app with its users and one case of ada.
type world struct {
	report.Repository
	app     *app.App
	people  map[uuid.UUID]*user.User
	held    *report.Case
	said    []report.Report
	lacking error
}

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type appsOf struct{ *world }

func (a appsOf) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != a.app.ID() {
		return nil, app.ErrNotFound
	}
	return a.app, nil
}

func (w *world) ByID(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]*user.User, error) {
	found := map[uuid.UUID]*user.User{}
	for _, id := range ids {
		if u := w.people[id]; u != nil {
			found[id] = u
		}
	}
	return found, w.lacking
}

func (w *world) Add(_ context.Context, _, _ uuid.UUID, r report.Report) (uuid.UUID, bool, error) {
	w.said = append(w.said, r)
	return w.held.ID, false, nil
}

func (w *world) Get(_ context.Context, appID, id uuid.UUID) (*report.Case, error) {
	if appID != w.held.AppID || id != w.held.ID {
		return nil, report.ErrNotFound
	}
	return w.held, nil
}

func (w *world) List(context.Context, uuid.UUID, report.Page) ([]*report.Case, error) {
	return []*report.Case{w.held, {ID: uuid.NewV7(), UserID: uuid.NewV7()}}, nil
}

func (w *world) Reports(context.Context, uuid.UUID, uuid.UUID, int) ([]report.Report, error) {
	return append(w.said, report.Report{ReporterID: uuid.NewV7()}), nil
}

func (w *world) Settle(ctx context.Context, appID, id uuid.UUID, s report.Settlement) (*report.Case, bool, error) {
	c, err := w.Get(ctx, appID, id)
	if err != nil {
		return nil, false, err
	}
	changed, err := c.Settle(s)
	return c, changed, err
}

func TestService(t *testing.T) {
	a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, now)
	one := func(pool uuid.UUID) *user.User {
		return user.Restore(uuid.NewV7(), pool, nil, "", "", user.Active, now)
	}
	ada, bo, stranger := one(a.PoolID()), one(a.PoolID()), one(uuid.NewV7())
	w := &world{app: a, people: map[uuid.UUID]*user.User{ada.ID(): ada, bo.ID(): bo, stranger.ID(): stranger}, held: &report.Case{ID: uuid.NewV7(), AppID: a.ID(), UserID: ada.ID()}}
	s := &reports.Service{Apps: appsOf{w}, Users: w, Reports: w, Tx: w, Clock: clock.Fixed(now)}
	ctx := t.Context()

	for name, x := range map[string]struct {
		c    reports.ReportUser
		want error
	}{
		"of a stranger":  {reports.ReportUser{AppID: a.ID(), UserID: stranger.ID(), ReporterID: bo.ID(), Kind: "spam"}, user.ErrNotFound},
		"by a stranger":  {reports.ReportUser{AppID: a.ID(), UserID: ada.ID(), ReporterID: stranger.ID(), Kind: "spam"}, user.ErrNotFound},
		"by nobody":      {reports.ReportUser{AppID: a.ID(), UserID: ada.ID(), ReporterID: uuid.NewV7(), Kind: "spam"}, user.ErrNotFound},
		"in no app":      {reports.ReportUser{AppID: uuid.NewV7(), UserID: ada.ID(), ReporterID: bo.ID(), Kind: "spam"}, app.ErrNotFound},
		"what is proper": {reports.ReportUser{AppID: a.ID(), UserID: ada.ID(), ReporterID: bo.ID(), Kind: "spam", Note: "n"}, nil},
	} {
		if r, err := s.Report(ctx, x.c); !errors.Is(err, x.want) || err == nil && r.CaseID != w.held.ID {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
	}
	if _, err := s.Report(ctx, reports.ReportUser{AppID: a.ID(), UserID: ada.ID(), ReporterID: bo.ID()}); err == nil {
		t.Error("a report of no kind")
	}
	if len(w.said) != 1 || w.said[0].Note != "n" || !w.said[0].At.Equal(now) {
		t.Errorf("stored %+v", w.said)
	}

	// Who is gone meanwhile is left out.
	if cases, _, err := s.List(ctx, reports.Query{AppID: a.ID()}); err != nil || len(cases) != 1 || cases[0].User != ada {
		t.Errorf("cases: %v, %v", cases, err)
	}
	if _, _, err := s.List(ctx, reports.Query{AppID: uuid.NewV7()}); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("cases of no app: %v", err)
	}
	if all, _, err := s.ReportsOf(ctx, a.ID(), w.held.ID, uuid.UUID{}, 0); err != nil || len(all) != 1 || all[0].Reporter != bo {
		t.Errorf("reports: %v, %v", all, err)
	}
	if _, _, err := s.ReportsOf(ctx, a.ID(), uuid.NewV7(), uuid.UUID{}, 0); !errors.Is(err, report.ErrNotFound) {
		t.Errorf("reports of no case: %v", err)
	}
	if _, err := s.Settle(ctx, reports.SettleCase{AppID: a.ID(), ID: w.held.ID, Upheld: true}); err == nil || !w.held.Settlement.At.IsZero() {
		t.Errorf("upheld without a reason: %v", err)
	}
	if c, err := s.Settle(ctx, reports.SettleCase{AppID: a.ID(), ID: w.held.ID, By: bo.ID(), Upheld: true, Reason: "r"}); err != nil || c.User != ada || c.Settlement.By != bo.ID() {
		t.Errorf("settled: %+v, %v", c, err)
	}
	if _, err := s.Settle(ctx, reports.SettleCase{AppID: a.ID(), ID: uuid.NewV7()}); !errors.Is(err, report.ErrNotFound) {
		t.Errorf("no case: %v", err)
	}

	w.lacking = errors.New("broken")
	_, _, listed := s.List(ctx, reports.Query{AppID: a.ID()})
	_, _, read := s.ReportsOf(ctx, a.ID(), w.held.ID, uuid.UUID{}, 0)
	_, got := s.Get(ctx, a.ID(), w.held.ID)
	_, told := s.Report(ctx, reports.ReportUser{AppID: a.ID(), UserID: ada.ID(), ReporterID: bo.ID(), Kind: "spam"})
	for i, err := range []error{listed, read, got, told} {
		if !errors.Is(err, w.lacking) {
			t.Errorf("%d: %v", i, err)
		}
	}
	w.lacking = nil
	delete(w.people, ada.ID())
	if _, err := s.Get(ctx, a.ID(), w.held.ID); !errors.Is(err, report.ErrNotFound) {
		t.Errorf("the case of who is gone: %v", err)
	}
}
