package machines

import (
	"context"

	"github.com/luminyra/ward/internal/domain/machine"
)

// EnrollMachine trades the enrollment code Code for the registration of
// PublicKey, named Name. An unknown, used or expired code, or one of a
// disabled machine, fails with machine.ErrInvalidEnrollment.
type EnrollMachine struct {
	Code      string
	PublicKey string
	Name      string
}

// Enrolled is the machine that enrolled, and its new key.
type Enrolled struct {
	Machine *machine.Machine
	Key     *machine.Key
}

type enrollMachine struct{ s *Service }

func (h enrollMachine) Handle(ctx context.Context, c EnrollMachine) (Enrolled, error) {
	s := h.s
	now := s.Clock.Now()
	digest, ok := machine.EnrollmentDigest(c.Code)
	if !ok {
		return Enrolled{}, machine.ErrInvalidEnrollment
	}
	k, err := machine.NewKey(c.PublicKey, c.Name, nil, now)
	if err != nil {
		return Enrolled{}, err
	}
	id, err := s.Machines.TakeEnrollment(ctx, digest, now)
	if err != nil {
		return Enrolled{}, err
	}
	m, err := s.Machines.Get(ctx, id)
	if err != nil {
		return Enrolled{}, err
	}
	if m.Disabled() {
		return Enrolled{}, machine.ErrInvalidEnrollment
	}
	if err := s.addKey(ctx, m, k, machine.Enrolled); err != nil {
		return Enrolled{}, err
	}
	// Read again, with the key.
	if m, err = s.Machines.Get(ctx, m.ID()); err != nil {
		return Enrolled{}, err
	}
	return Enrolled{Machine: m, Key: k}, nil
}
