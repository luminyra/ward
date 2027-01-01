package rpc

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// operatorCases implements ReportCases with one case, over a spy.
type operatorCases struct {
	*spy
	held reports.Case
	next uuid.UUID
}

func (o operatorCases) List(_ context.Context, q reports.Query) ([]reports.Case, uuid.UUID, error) {
	return []reports.Case{o.held}, o.next, o.record("List", q)
}

func (o operatorCases) Get(_ context.Context, appID, id uuid.UUID) (reports.Case, error) {
	return o.held, o.record("Get", appID, id)
}

func (o operatorCases) ReportsOf(_ context.Context, appID, id, before uuid.UUID, size int) ([]reports.Report, uuid.UUID, error) {
	return []reports.Report{{ID: id, Kind: "spam", Note: "n", At: time.Unix(5, 0), Reporter: ada}}, o.next, o.record("ReportsOf", appID, id, before, size)
}

func (o operatorCases) Settle(_ context.Context, c reports.SettleCase) (reports.Case, error) {
	return o.held, o.record("Settle", c)
}

func TestReportCases(t *testing.T) {
	used, next, by := &spy{}, uuid.NewV7(), uuid.NewV7()
	c := &report.Case{
		ID: uuid.NewV7(), AppID: shop.ID(), UserID: ada.ID(), OpenedAt: time.Unix(1, 0), LastAt: time.Unix(2, 0),
		Kinds: []report.KindCount{{Kind: "spam", Count: 2}, {Kind: "other", Count: 1}},
	}
	s := NewUserAdminServer(operatorUsers{spy: used}, operatorCases{spy: used, held: reports.Case{Case: c, User: ada}, next: next})
	appID, caseID := shop.ID().String(), c.ID.String()
	ctx := context.WithValue(t.Context(), callerKey{}, caller{kind: operator, UserID: by})

	listed, err := s.ListReportCases(ctx, &userv1.ListReportCasesRequest{AppId: appID, Settled: true, UserId: ada.ID().String(), PageSize: 5, PageToken: next.String()})
	expect(t, used, "List", err)
	if want := (reports.Query{AppID: shop.ID(), Settled: true, UserID: ada.ID(), Before: next, Size: 5}); used.args[0] != want || listed.GetNextPageToken() != next.String() {
		t.Errorf("%v from %v", listed, used.args)
	}
	if x := listed.GetCases()[0]; x.GetReportCount() != 3 || len(x.GetKinds()) != 2 || x.GetUser().GetUserId() != ada.ID().String() || x.GetSettleTime() != nil || x.GetOperatorId() != "" {
		t.Errorf("open: %v", x)
	}
	c.Settlement = report.Settlement{At: time.Unix(3, 0), By: by, Upheld: true, Reason: "r"}
	got, err := s.GetReportCase(ctx, &userv1.GetReportCaseRequest{AppId: appID, CaseId: caseID})
	expect(t, used, "Get", err)
	if got.GetSettleTime().GetSeconds() != 3 || !got.GetUpheld() || got.GetReason() != "r" || got.GetOperatorId() != by.String() {
		t.Errorf("settled: %v", got)
	}
	said, err := s.ListCaseReports(ctx, &userv1.ListCaseReportsRequest{AppId: appID, CaseId: caseID})
	expect(t, used, "ReportsOf", err)
	if r := said.GetReports()[0]; r.GetKind() != "spam" || r.GetNote() != "n" || r.GetReporter().GetUserId() != ada.ID().String() || r.GetCreateTime().GetSeconds() != 5 {
		t.Errorf("reports: %v", said)
	}
	_, err = s.SettleReportCase(ctx, &userv1.SettleReportCaseRequest{AppId: appID, CaseId: caseID, Upheld: true, Reason: "r"})
	expect(t, used, "Settle", err)
	if want := (reports.SettleCase{AppID: shop.ID(), ID: c.ID, By: by, Upheld: true, Reason: "r"}); used.args[0] != want {
		t.Errorf("settled with %v", used.args)
	}

	// What is no ID names nothing.
	for name, x := range map[string]struct {
		call func(app, id string) error
	}{
		"get": {func(a, id string) error {
			_, err := s.GetReportCase(ctx, &userv1.GetReportCaseRequest{AppId: a, CaseId: id})
			return err
		}},
		"reports": {func(a, id string) error {
			_, err := s.ListCaseReports(ctx, &userv1.ListCaseReportsRequest{AppId: a, CaseId: id})
			return err
		}},
		"settle": {func(a, id string) error {
			_, err := s.SettleReportCase(ctx, &userv1.SettleReportCaseRequest{AppId: a, CaseId: id})
			return err
		}},
	} {
		if err := x.call(appID, "nope"); !errors.Is(err, report.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
		if err := x.call("nope", caseID); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of no app: %v", name, err)
		}
	}
	for _, r := range []*userv1.ListReportCasesRequest{{AppId: "nope"}, {AppId: appID, UserId: "nope"}, {AppId: appID, PageToken: "nope"}} {
		if _, err := s.ListReportCases(ctx, r); err == nil {
			t.Errorf("listed %v", r)
		}
	}
	if _, err := s.ListCaseReports(ctx, &userv1.ListCaseReportsRequest{AppId: appID, CaseId: caseID, PageToken: "nope"}); err == nil {
		t.Error("a garbled page token was accepted")
	}

	// Each fails as its use case does.
	used.err = errors.New("broken")
	_, list := s.ListReportCases(ctx, &userv1.ListReportCasesRequest{AppId: appID})
	_, get := s.GetReportCase(ctx, &userv1.GetReportCaseRequest{AppId: appID, CaseId: caseID})
	_, read := s.ListCaseReports(ctx, &userv1.ListCaseReportsRequest{AppId: appID, CaseId: caseID})
	_, settle := s.SettleReportCase(ctx, &userv1.SettleReportCaseRequest{AppId: appID, CaseId: caseID})
	for i, err := range []error{list, get, read, settle} {
		if !errors.Is(err, used.err) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

func TestDisableUserTellsWhy(t *testing.T) {
	used := &spy{}
	s := NewUserAdminServer(operatorUsers{spy: used}, nil)
	end := time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC)
	_, err := s.DisableUser(t.Context(), &userv1.DisableUserRequest{AppId: shop.ID().String(), UserId: ada.ID().String(), Reason: "spam", EndTime: timestamppb.New(end)})
	expect(t, used, "Disable", err)
	if used.args[2] != (user.Disabling{Reason: "spam", Until: end}) {
		t.Errorf("disabled with %v", used.args)
	}
	u := *ada
	u.Disable(user.Disabling{Reason: "spam", Until: end})
	if p := userToProto(&u); !p.GetDisabled() || p.GetDisableReason() != "spam" || !p.GetDisableEndTime().AsTime().Equal(end) {
		t.Errorf("told %v", p)
	}
}
