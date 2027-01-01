package reports

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/report"
)

// SettleCase closes the case ID of the app. It does nothing to the user.
type SettleCase struct {
	AppID, ID uuid.UUID
	// By is the user who does it, or zero for the holder of the admin token.
	By     uuid.UUID
	Upheld bool
	Reason string
}

type settleCase struct{ s *Service }

func (h settleCase) Handle(ctx context.Context, c SettleCase) (Case, error) {
	s := h.s
	settlement, err := report.NewSettlement(c.By, c.Upheld, c.Reason, s.Clock.Now())
	if err != nil {
		return Case{}, err
	}
	settled, _, err := s.Reports.Settle(ctx, c.AppID, c.ID, settlement)
	if err != nil {
		return Case{}, err
	}
	return s.withUser(ctx, settled)
}
