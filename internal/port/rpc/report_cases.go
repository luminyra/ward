package rpc

import (
	"context"
	"uuid"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ReportCases are the operator's use cases on reports of users; see
// reports.Service.
type ReportCases interface {
	List(ctx context.Context, q reports.Query) ([]reports.Case, uuid.UUID, error)
	Get(ctx context.Context, appID, id uuid.UUID) (reports.Case, error)
	ReportsOf(ctx context.Context, appID, id, before uuid.UUID, size int) ([]reports.Report, uuid.UUID, error)
	Settle(ctx context.Context, c reports.SettleCase) (reports.Case, error)
}

// caseIDs reads the IDs of an app and a case of it. A malformed one names
// neither.
func caseIDs(appID, caseID string) (a, c uuid.UUID, err error) {
	if a, err = app.ParseID(appID); err != nil {
		return a, c, err
	}
	if c, err = uuid.Parse(caseID); err != nil {
		return a, c, report.ErrNotFound
	}
	return a, c, nil
}

func (s *UserAdminServer) ListReportCases(ctx context.Context, req *userv1.ListReportCasesRequest) (*userv1.ListReportCasesResponse, error) {
	appID, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	q := reports.Query{AppID: appID, Settled: req.GetSettled(), Size: int(req.GetPageSize())}
	if req.GetUserId() != "" {
		if q.UserID, err = user.ParseID(req.GetUserId()); err != nil {
			return nil, err
		}
	}
	if q.Before, err = pageToken(req.GetPageToken()); err != nil {
		return nil, err
	}
	cases, next, err := s.cases.List(ctx, q)
	if err != nil {
		return nil, err
	}
	resp := &userv1.ListReportCasesResponse{Cases: make([]*userv1.ReportCase, len(cases)), NextPageToken: nextToken(next)}
	for i, c := range cases {
		resp.Cases[i] = reportCaseToProto(c)
	}
	return resp, nil
}

func (s *UserAdminServer) GetReportCase(ctx context.Context, req *userv1.GetReportCaseRequest) (*userv1.ReportCase, error) {
	appID, id, err := caseIDs(req.GetAppId(), req.GetCaseId())
	if err != nil {
		return nil, err
	}
	c, err := s.cases.Get(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	return reportCaseToProto(c), nil
}

func (s *UserAdminServer) ListCaseReports(ctx context.Context, req *userv1.ListCaseReportsRequest) (*userv1.ListCaseReportsResponse, error) {
	appID, id, err := caseIDs(req.GetAppId(), req.GetCaseId())
	if err != nil {
		return nil, err
	}
	before, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	all, next, err := s.cases.ReportsOf(ctx, appID, id, before, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &userv1.ListCaseReportsResponse{Reports: make([]*userv1.UserReport, len(all)), NextPageToken: nextToken(next)}
	for i, r := range all {
		resp.Reports[i] = &userv1.UserReport{
			ReportId: r.ID.String(), Reporter: userToProto(r.Reporter), Kind: r.Kind, Note: r.Note, CreateTime: timestamppb.New(r.At),
		}
	}
	return resp, nil
}

func (s *UserAdminServer) SettleReportCase(ctx context.Context, req *userv1.SettleReportCaseRequest) (*userv1.ReportCase, error) {
	appID, id, err := caseIDs(req.GetAppId(), req.GetCaseId())
	if err != nil {
		return nil, err
	}
	c, err := s.cases.Settle(ctx, reports.SettleCase{AppID: appID, ID: id, By: callerOf(ctx).UserID, Upheld: req.GetUpheld(), Reason: req.GetReason()})
	if err != nil {
		return nil, err
	}
	return reportCaseToProto(c), nil
}

func reportCaseToProto(c reports.Case) *userv1.ReportCase {
	out := &userv1.ReportCase{
		CaseId: c.ID.String(), User: userToProto(c.User), ReportCount: c.Reports(), Kinds: make([]*userv1.ReportKindCount, len(c.Kinds)),
		CreateTime: timestamppb.New(c.OpenedAt), LastReportTime: timestamppb.New(c.LastAt),
	}
	for i, k := range c.Kinds {
		out.Kinds[i] = &userv1.ReportKindCount{Kind: k.Kind, Count: k.Count}
	}
	if s := c.Settlement; !s.At.IsZero() {
		out.SettleTime, out.Upheld, out.Reason = timestamppb.New(s.At), s.Upheld, s.Reason
		if s.By != (uuid.UUID{}) {
			out.OperatorId = s.By.String()
		}
	}
	return out
}
