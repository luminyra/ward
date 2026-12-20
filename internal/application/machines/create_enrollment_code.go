package machines

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// CreateEnrollmentCode makes a code with which the machine ID of the app
// AppID registers a key of its own, voiding any earlier one.
type CreateEnrollmentCode struct{ AppID, ID uuid.UUID }

type createEnrollmentCode struct{ s *Service }

func (h createEnrollmentCode) Handle(ctx context.Context, c CreateEnrollmentCode) (machine.EnrollmentCode, error) {
	if _, err := h.s.Get(ctx, Caller{AppID: c.AppID}, c.ID); err != nil {
		return machine.EnrollmentCode{}, err
	}
	code := machine.NewEnrollmentCode(h.s.Clock.Now(), h.s.EnrollmentTTL)
	digest, _ := machine.EnrollmentDigest(code.Code)
	return code, h.s.Machines.SetEnrollment(ctx, c.ID, digest, code.ExpiresAt)
}
