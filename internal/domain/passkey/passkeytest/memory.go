package passkeytest

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/passkey"
)

// Memory is a passkey.Repository and, through its Challenges, a
// passkey.ChallengeRepository. It hands out copies, as a database does.
type Memory struct {
	// Keys holds the passkeys by ID.
	Keys map[uuid.UUID]passkey.Passkey
	// Asked holds the challenges that wait.
	Asked map[uuid.UUID]passkey.Challenge
	// Err, if set, fails every call.
	Err error
}

// NewMemory returns an empty Memory.
func NewMemory() *Memory {
	return &Memory{Keys: map[uuid.UUID]passkey.Passkey{}, Asked: map[uuid.UUID]passkey.Challenge{}}
}

// Snapshot returns a function that restores what Memory holds now, for a fake
// transaction that rolls back.
func (m *Memory) Snapshot() func() {
	keys, asked := maps.Clone(m.Keys), maps.Clone(m.Asked)
	return func() { m.Keys, m.Asked = keys, asked }
}

func (m *Memory) Add(_ context.Context, p *passkey.Passkey) error {
	if m.Err != nil {
		return m.Err
	}
	for _, have := range m.Keys {
		if have.RPID() == p.RPID() && bytes.Equal(have.CredentialID(), p.CredentialID()) {
			return passkey.ErrExists
		}
	}
	m.Keys[p.ID()] = *p
	return nil
}

func (m *Memory) Find(_ context.Context, rpID string, credentialID []byte) (*passkey.Passkey, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	for _, p := range m.Keys {
		if p.RPID() == rpID && bytes.Equal(p.CredentialID(), credentialID) {
			return &p, nil
		}
	}
	return nil, passkey.ErrNotFound
}

// OfUser returns the user's passkeys, oldest first: their IDs are in that
// order.
func (m *Memory) OfUser(_ context.Context, userID uuid.UUID) ([]*passkey.Passkey, error) {
	var found []*passkey.Passkey
	for _, p := range m.Keys {
		if p.UserID() == userID {
			found = append(found, &p)
		}
	}
	slices.SortFunc(found, func(a, b *passkey.Passkey) int {
		x, y := a.ID(), b.ID()
		return bytes.Compare(x[:], y[:])
	})
	return found, m.Err
}

func (m *Memory) Used(_ context.Context, p *passkey.Passkey) error {
	if m.Err != nil {
		return m.Err
	}
	m.Keys[p.ID()] = *p
	return nil
}

func (m *Memory) Delete(_ context.Context, userID, id uuid.UUID) error {
	if m.Err != nil {
		return m.Err
	}
	if p, ok := m.Keys[id]; !ok || p.UserID() != userID {
		return passkey.ErrNotFound
	}
	delete(m.Keys, id)
	return nil
}

func (m *Memory) DeleteAllOfUser(_ context.Context, userID uuid.UUID) (int64, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	before := len(m.Keys)
	maps.DeleteFunc(m.Keys, func(_ uuid.UUID, p passkey.Passkey) bool { return p.UserID() == userID })
	return int64(before - len(m.Keys)), nil
}

// Challenges returns the challenges that wait.
func (m *Memory) Challenges() passkey.ChallengeRepository { return challenges{m} }

type challenges struct{ m *Memory }

func (c challenges) Add(_ context.Context, asked *passkey.Challenge) error {
	if c.m.Err != nil {
		return c.m.Err
	}
	c.m.Asked[asked.ID()] = *asked
	return nil
}

func (c challenges) Take(_ context.Context, appID, id uuid.UUID) (*passkey.Challenge, error) {
	if c.m.Err != nil {
		return nil, c.m.Err
	}
	asked, ok := c.m.Asked[id]
	if !ok || asked.AppID() != appID {
		return nil, passkey.ErrNoChallenge
	}
	delete(c.m.Asked, id)
	return &asked, nil
}
