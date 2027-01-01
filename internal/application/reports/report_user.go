package reports

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/user"
)

// ReportUser says that ReporterID reported UserID, both users of the app.
type ReportUser struct {
	AppID, UserID, ReporterID uuid.UUID
	Kind, Note                string
}

// Reported is where a report went.
type Reported struct {
	CaseID uuid.UUID
	// Duplicate says that the reporter had reported the user in this case,
	// and that report stands.
	Duplicate bool
}

type reportUser struct{ s *Service }

func (h reportUser) Handle(ctx context.Context, c ReportUser) (Reported, error) {
	s := h.s
	r, err := report.New(c.UserID, c.ReporterID, c.Kind, c.Note, s.Clock.Now())
	if err != nil {
		return Reported{}, err
	}
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Reported{}, err
	}
	ids := []uuid.UUID{c.UserID, c.ReporterID}
	people, err := s.Users.ByID(ctx, ids)
	if err != nil {
		return Reported{}, err
	}
	for _, id := range ids {
		if u := people[id]; u == nil || u.PoolID() != a.PoolID() {
			return Reported{}, user.ErrNotFound
		}
	}
	caseID, duplicate, err := s.Reports.Add(ctx, c.AppID, c.UserID, r)
	return Reported{CaseID: caseID, Duplicate: duplicate}, err
}
