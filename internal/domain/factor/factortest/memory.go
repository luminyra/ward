// Package factortest keeps second factors in memory for the tests of the use
// cases.
package factortest

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238, as the code under test.
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/factor"
)

// Memory is a factor.Repository and, through its Pending, a
// factor.PendingRepository. It hands out copies, as a database does.
type Memory struct {
	// TOTPs holds each user's authenticator.
	TOTPs map[uuid.UUID]factor.TOTP
	// Codes holds the digests of each user's unused recovery codes.
	Codes map[uuid.UUID][]factor.Digest
	// Waiting holds the sign-ins that wait.
	Waiting map[uuid.UUID]factor.Pending
	// Err, if set, fails every call.
	Err error
}

// New returns an empty Memory.
func New() *Memory {
	return &Memory{
		TOTPs: map[uuid.UUID]factor.TOTP{}, Codes: map[uuid.UUID][]factor.Digest{}, Waiting: map[uuid.UUID]factor.Pending{},
	}
}

// Snapshot returns a function that restores what Memory holds now, for a fake
// transaction that rolls back.
func (m *Memory) Snapshot() func() {
	totps, codes, waiting := maps.Clone(m.TOTPs), maps.Clone(m.Codes), maps.Clone(m.Waiting)
	return func() { m.TOTPs, m.Codes, m.Waiting = totps, codes, waiting }
}

func (m *Memory) Enrolled(_ context.Context, userID uuid.UUID) (bool, error) {
	t, ok := m.TOTPs[userID]
	return ok && t.Confirmed(), m.Err
}

func (m *Memory) TOTP(_ context.Context, userID uuid.UUID) (*factor.TOTP, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	t, ok := m.TOTPs[userID]
	if !ok {
		return nil, factor.ErrNotEnrolled
	}
	return &t, nil
}

func (m *Memory) PutTOTP(_ context.Context, t *factor.TOTP) error {
	if m.Err != nil {
		return m.Err
	}
	m.TOTPs[t.UserID()] = *t
	return nil
}

func (m *Memory) UpdateTOTP(ctx context.Context, userID uuid.UUID, fn func(*factor.TOTP) error) error {
	t, err := m.TOTP(ctx, userID)
	if err != nil {
		return err
	}
	if err := fn(t); err != nil {
		return err
	}
	return m.PutTOTP(ctx, t)
}

func (m *Memory) PutRecoveryCodes(_ context.Context, userID uuid.UUID, digests []factor.Digest) error {
	if m.Err != nil {
		return m.Err
	}
	m.Codes[userID] = slices.Clone(digests)
	return nil
}

func (m *Memory) UseRecoveryCode(_ context.Context, userID uuid.UUID, digest factor.Digest) (int, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	i := slices.Index(m.Codes[userID], digest)
	if i < 0 {
		return 0, factor.ErrInvalidCode
	}
	m.Codes[userID] = slices.Delete(slices.Clone(m.Codes[userID]), i, i+1)
	return len(m.Codes[userID]), nil
}

func (m *Memory) RecoveryCodesLeft(_ context.Context, userID uuid.UUID) (int, error) {
	return len(m.Codes[userID]), m.Err
}

func (m *Memory) Remove(_ context.Context, userID uuid.UUID) error {
	if m.Err != nil {
		return m.Err
	}
	if _, ok := m.TOTPs[userID]; !ok {
		return factor.ErrNotEnrolled
	}
	delete(m.TOTPs, userID)
	delete(m.Codes, userID)
	return nil
}

// Code is what an authenticator with the secret shows at the time, computed
// as RFC 6238 says, apart from the code under test.
func Code(secret []byte, at time.Time) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(at.Unix()/30))) //nolint:gosec // Times since 1970 are positive.
	sum := mac.Sum(nil)
	value := binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0x0f:]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}

// Enroll gives the user a confirmed authenticator and the recovery codes,
// which it returns with the authenticator's secret.
func (m *Memory) Enroll(userID uuid.UUID, at time.Time) (secret []byte, recovery []string) {
	t := factor.NewTOTP(userID, at)
	// Confirm it in a period long past, so that no code of the test's is
	// used up.
	earlier := at.Add(-time.Hour)
	if err := t.Verify(Code(t.Secret(), earlier), earlier); err != nil {
		panic(err)
	}
	codes, digests := factor.NewRecoveryCodes()
	m.TOTPs[userID], m.Codes[userID] = *t, digests
	return t.Secret(), codes
}

// Pending returns the sign-ins that wait.
func (m *Memory) Pending() Pending { return Pending{m} }

// Pending is a factor.PendingRepository over a Memory.
type Pending struct{ m *Memory }

func (p Pending) DeleteAllOfUser(_ context.Context, userID uuid.UUID) error {
	if p.m.Err != nil {
		return p.m.Err
	}
	maps.DeleteFunc(p.m.Waiting, func(_ uuid.UUID, w factor.Pending) bool { return w.UserID() == userID })
	return nil
}

func (p Pending) Add(_ context.Context, waiting *factor.Pending) error {
	if p.m.Err != nil {
		return p.m.Err
	}
	p.m.Waiting[waiting.ID()] = *waiting
	return nil
}

func (p Pending) Find(_ context.Context, appID, id uuid.UUID) (*factor.Pending, error) {
	if p.m.Err != nil {
		return nil, p.m.Err
	}
	waiting, ok := p.m.Waiting[id]
	if !ok || waiting.AppID() != appID {
		return nil, factor.ErrNoPending
	}
	return &waiting, nil
}

func (p Pending) Use(ctx context.Context, appID, id uuid.UUID, fn func(context.Context, *factor.Pending) error) (*factor.Pending, error) {
	waiting, err := p.Find(ctx, appID, id)
	if err != nil {
		return nil, err
	}
	if err := fn(ctx, waiting); err != nil {
		p.m.Waiting[id] = *waiting
		return nil, err
	}
	delete(p.m.Waiting, id)
	return waiting, nil
}
