//go:build integration

package persistence_test

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestReportRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx, repo := t.Context(), persistence.NewReportRepository(db)
	shop, blog := newApp(t, db), newApp(t, db)
	ada, bo := newUser(t, db, shop.PoolID(), "ada@example.test"), newUser(t, db, shop.PoolID(), "bo@example.test")
	now := time.Now().UTC().Truncate(time.Microsecond)
	said := func(of, by *user.User, kind string, at time.Time) (uuid.UUID, bool) {
		t.Helper()
		r, err := report.New(of.ID(), by.ID(), kind, "note", at)
		if err != nil {
			t.Fatal(err)
		}
		id, duplicate, err := repo.Add(ctx, shop.ID(), of.ID(), r)
		if err != nil {
			t.Fatal(err)
		}
		return id, duplicate
	}

	// However many report at once, they make one case, with one report each.
	ids := make([]uuid.UUID, 12)
	var wg sync.WaitGroup
	for i := range ids {
		by := bo
		if i%4 != 0 {
			by = newUser(t, db, shop.PoolID(), "u"+string(rune('a'+i%4))+uuid.NewV7().String()+"@example.test")
		}
		wg.Go(func() {
			r, err := report.New(ada.ID(), by.ID(), []string{"spam", "other"}[i%2], "", now.Add(time.Duration(i)*time.Second))
			if err == nil {
				ids[i], _, err = repo.Add(ctx, shop.ID(), ada.ID(), r)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(slices.Compact(slices.Clone(ids))) != 1 {
		t.Fatalf("cases: %v", ids)
	}
	c, err := repo.Get(ctx, shop.ID(), ids[0])
	if err != nil || c.Reports() != 10 || c.UserID != ada.ID() || c.AppID != shop.ID() || len(c.Kinds) != 2 || c.Settlement != (report.Settlement{}) || c.LastAt.Before(c.OpenedAt) {
		t.Fatalf("%+v, %v", c, err)
	}
	for _, x := range [][2]uuid.UUID{{blog.ID(), ids[0]}, {shop.ID(), uuid.NewV7()}} {
		if _, err := repo.Get(ctx, x[0], x[1]); !errors.Is(err, report.ErrNotFound) {
			t.Errorf("get: %v", err)
		}
		if _, _, err := repo.Settle(ctx, x[0], x[1], report.Settlement{At: now}); !errors.Is(err, report.ErrNotFound) {
			t.Errorf("settle: %v", err)
		}
	}
	first, err := repo.Reports(ctx, ids[0], uuid.UUID{}, 6)
	if err != nil || len(first) != 6 {
		t.Fatalf("%d reports, %v", len(first), err)
	}
	if rest, err := repo.Reports(ctx, ids[0], first[5].ID, 6); err != nil || len(rest) != 4 {
		t.Fatalf("%d more reports, %v", len(rest), err)
	}

	s := report.Settlement{At: now.Add(time.Hour), By: bo.ID(), Upheld: true, Reason: "rule 1"}
	if c, changed, err := repo.Settle(ctx, shop.ID(), ids[0], s); err != nil || !changed || c.Reports() != 10 {
		t.Fatalf("settle: %v, %v", changed, err)
	}
	if _, changed, err := repo.Settle(ctx, shop.ID(), ids[0], s); err != nil || changed {
		t.Errorf("again: %v, %v", changed, err)
	}
	if _, _, err := repo.Settle(ctx, shop.ID(), ids[0], report.Settlement{At: now}); !errors.Is(err, report.ErrSettled) {
		t.Errorf("the other way: %v", err)
	}
	c, err = repo.Get(ctx, shop.ID(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if c.Settlement.At = c.Settlement.At.UTC(); !reflect.DeepEqual(c.Settlement, s) {
		t.Errorf("settlement: %+v", c.Settlement)
	}
	later, duplicate := said(ada, bo, "spam", now.Add(2*time.Hour))
	if later == ids[0] || duplicate {
		t.Error("a report joined a settled case")
	}
	other, _ := said(bo, ada, "spam", now)
	list := func(p report.Page) []uuid.UUID {
		t.Helper()
		p.Limit = 10
		all, err := repo.List(ctx, shop.ID(), p)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]uuid.UUID, len(all))
		for i, c := range all {
			ids[i] = c.ID
		}
		return ids
	}
	for name, x := range map[string]struct {
		page report.Page
		want []uuid.UUID
	}{
		"open":      {report.Page{}, []uuid.UUID{other, later}},
		"the next":  {report.Page{Before: other}, []uuid.UUID{later}},
		"of bo":     {report.Page{UserID: bo.ID()}, []uuid.UUID{other}},
		"settled":   {report.Page{Settled: true}, []uuid.UUID{ids[0]}},
		"bo's past": {report.Page{Settled: true, UserID: bo.ID()}, nil},
	} {
		if got := list(x.page); !slices.Equal(got, x.want) {
			t.Errorf("%s: %v, want %v", name, got, x.want)
		}
	}

	// The operator who settled it may go, and what nobody reports any more is
	// not listed while it is open.
	users := persistence.NewUserRepository(db)
	if err := users.Delete(ctx, bo.ID()); err != nil {
		t.Fatal(err)
	}
	if c, err := repo.Get(ctx, shop.ID(), ids[0]); err != nil || c.Settlement.By != (uuid.UUID{}) || c.Reports() != 9 {
		t.Errorf("after bo left: %+v, %v", c, err)
	}
	if got := list(report.Page{}); len(got) != 0 {
		t.Errorf("open after bo left: %v", got)
	}
	if n, err := repo.DeleteSettledBefore(ctx, s.At); err != nil || n != 0 {
		t.Errorf("deleted %d too soon, %v", n, err)
	}
	if n, err := repo.DeleteSettledBefore(ctx, s.At.Add(time.Second)); err != nil || n != 1 {
		t.Errorf("deleted %d, %v", n, err)
	}
}

func TestUsersDisabledForATime(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx, repo := t.Context(), persistence.NewUserRepository(db)
	shop := newApp(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	off := func(name string, d user.Disabling) uuid.UUID {
		t.Helper()
		u := newUser(t, db, shop.PoolID(), name+"@example.test")
		if err := repo.Update(ctx, u.ID(), func(u *user.User) error { u.Disable(d); return nil }); err != nil {
			t.Fatal(err)
		}
		return u.ID()
	}
	long, just := off("long", user.Disabling{Reason: "spam", Until: now.Add(-time.Hour)}), off("just", user.Disabling{Until: now})
	later, open := off("later", user.Disabling{Until: now.Add(time.Second)}), off("open", user.Disabling{Reason: "for good"})
	if due, err := repo.DueToBeEnabled(ctx, now, 10); err != nil || !slices.Equal(due, []uuid.UUID{long, just}) {
		t.Errorf("due: %v, %v", due, err)
	}
	if due, err := repo.DueToBeEnabled(ctx, now, 1); err != nil || !slices.Equal(due, []uuid.UUID{long}) {
		t.Errorf("the first due: %v, %v", due, err)
	}
	found, err := repo.ByID(ctx, []uuid.UUID{long, later, open, uuid.NewV7()})
	if err != nil || len(found) != 3 || found[long].Disabling() != (user.Disabling{Reason: "spam", Until: now.Add(-time.Hour)}) ||
		found[open].Disabling() != (user.Disabling{Reason: "for good"}) || found[later].Email().String() != "later@example.test" {
		t.Errorf("by ID: %v, %v", found, err)
	}
	if none, err := repo.ByID(ctx, nil); err != nil || len(none) != 0 {
		t.Errorf("nobody: %v, %v", none, err)
	}
	if err := repo.Update(ctx, long, func(u *user.User) error { u.Enable(); return nil }); err != nil {
		t.Fatal(err)
	}
	if u, err := repo.Get(ctx, long); err != nil || !u.CanSignIn() || u.Disabling() != (user.Disabling{}) {
		t.Errorf("enabled: %+v, %v", u, err)
	}
}
