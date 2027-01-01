package changes_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// reported is one case, which takes one report of each user.
type reported struct {
	report.Repository
	held report.Case
	from map[uuid.UUID]bool
	fail error
}

func (r *reported) Add(_ context.Context, _, _ uuid.UUID, e report.Report) (uuid.UUID, bool, error) {
	duplicate := r.from[e.ReporterID]
	r.from[e.ReporterID] = true
	return r.held.ID, duplicate, r.fail
}

func (r *reported) Settle(_ context.Context, _, _ uuid.UUID, s report.Settlement) (*report.Case, bool, error) {
	changed, err := r.held.Settle(s)
	return &r.held, changed, errors.Join(err, r.fail)
}

func TestReportsTellTheApp(t *testing.T) {
	shop, ada, bo := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	s := &store{}
	held := &reported{from: map[uuid.UUID]bool{}, held: report.Case{ID: uuid.NewV7(), AppID: shop, UserID: ada, Kinds: []report.KindCount{{Kind: "spam", Count: 3}}}}
	reports := changes.NewReports(held, unitOf(s, s, s))
	ctx := t.Context()
	r, err := report.New(ada, bo, "spam", "a secret note", now)
	if err != nil {
		t.Fatal(err)
	}
	upheld := report.Settlement{At: now.Add(time.Hour), Upheld: true, Reason: "rule 1"}
	for range 2 {
		if _, _, err := reports.Add(ctx, shop, ada, r); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, _, err := reports.Settle(ctx, shop, held.held.ID, upheld); err != nil {
			t.Fatal(err)
		}
	}
	held.fail = errors.New("broken")
	if _, _, err := reports.Add(ctx, shop, ada, report.Report{ID: uuid.NewV7(), ReporterID: shop}); !errors.Is(err, held.fail) {
		t.Errorf("add: %v", err)
	}
	if _, _, err := reports.Settle(ctx, shop, held.held.ID, upheld); !errors.Is(err, held.fail) {
		t.Errorf("settle: %v", err)
	}

	if len(s.staged) != 2 {
		t.Fatalf("staged %d events", len(s.staged))
	}
	for _, m := range s.staged {
		if m.Key != ada.String() || m.Headers["ward-app-id"] != shop.String() {
			t.Errorf("message: %+v", m)
		}
	}
	made, err := event.Decode[event.ReportData]("evt", s.staged[0].Payload)
	if want := (event.ReportData{
		AppID: shop.String(), UserID: ada.String(), CaseID: held.held.ID.String(), ReportID: r.ID.String(), ReporterID: bo.String(), Kind: "spam", CreateTime: now.UTC(),
	}); err != nil || made.Type != event.ReportCreated || made.Data != want {
		t.Errorf("%+v, %v", made, err)
	}
	settled, err := event.Decode[event.ReportSettledData]("evt", s.staged[1].Payload)
	if want := (event.ReportSettledData{
		AppID: shop.String(), UserID: ada.String(), CaseID: held.held.ID.String(), Resolution: event.Upheld, Reason: "rule 1", ReportCount: 3, SettleTime: now.Add(time.Hour).UTC(),
	}); err != nil || settled.Type != event.ReportSettled || settled.Data != want {
		t.Errorf("%+v, %v", settled, err)
	}
}

// Another reason or end for a disabled user is news to the apps.
func TestUsersTellWhyOneIsDisabled(t *testing.T) {
	s := &store{shared: []uuid.UUID{uuid.NewV7()}}
	s.held = user.Restore(uuid.NewV7(), uuid.NewV7(), nil, "", "hash", user.Active, now)
	users, until := changes.NewUsers(s, unitOf(s, s, s), clock.Fixed(now)), now.Add(time.Hour).UTC()
	for _, d := range []user.Disabling{{Reason: "spam", Until: until}, {Reason: "spam", Until: until}, {Reason: "abuse"}} {
		if err := users.Update(t.Context(), s.held.ID(), func(u *user.User) error { u.Disable(d); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.staged) != 2 {
		t.Fatalf("staged %d events", len(s.staged))
	}
	var first struct{ Data event.UserData }
	if err := json.Unmarshal(s.staged[0].Payload, &first); err != nil || first.Data.User.DisableReason != "spam" || !first.Data.User.DisableEndTime.Equal(until) {
		t.Errorf("%s, %v", s.staged[0].Payload, err)
	}
}
