// Package identitytest keeps identities and sign-ins under way in memory, for
// the tests of what uses them.
package identitytest

import (
	"cmp"
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/identity"
)

// Memory implements identity.Repository and, as Flows, identity.FlowRepository.
type Memory struct {
	Identities map[uuid.UUID]identity.Identity
	flows      map[[sha256.Size]byte]identity.Flow
	// Err, if set, fails every call.
	Err error
}

// NewMemory holds nothing.
func NewMemory() *Memory {
	return &Memory{Identities: map[uuid.UUID]identity.Identity{}, flows: map[[sha256.Size]byte]identity.Flow{}}
}

// Snapshot returns a function that restores the identities held now.
func (m *Memory) Snapshot() func() {
	kept := maps.Clone(m.Identities)
	return func() { m.Identities = kept }
}

func (m *Memory) Add(_ context.Context, i *identity.Identity) error {
	if m.Err != nil {
		return m.Err
	}
	for _, have := range m.Identities {
		if have.PoolID == i.PoolID && have.Issuer == i.Issuer && have.Subject == i.Subject {
			return identity.ErrTaken
		}
		for app, openID := range i.OpenIDs {
			if have.PoolID == i.PoolID && have.OpenIDs[app] == openID {
				return identity.ErrTaken
			}
		}
	}
	kept := *i
	kept.OpenIDs = maps.Clone(i.OpenIDs)
	m.Identities[i.ID] = kept
	return nil
}

func (m *Memory) FindByOpenID(_ context.Context, poolID uuid.UUID, appID, openID string) (*identity.Identity, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	for _, i := range m.Identities {
		if i.PoolID == poolID && i.OpenIDs[appID] == openID {
			return &i, nil
		}
	}
	return nil, identity.ErrNotFound
}

func (m *Memory) SetOpenID(_ context.Context, i *identity.Identity, appID, openID string) error {
	if m.Err != nil {
		return m.Err
	}
	for id, have := range m.Identities {
		if id != i.ID && have.PoolID == i.PoolID && have.OpenIDs[appID] == openID {
			return identity.ErrTaken
		}
	}
	held, ok := m.Identities[i.ID]
	if !ok {
		return identity.ErrNotFound
	}
	held.OpenIDs = maps.Clone(held.OpenIDs)
	if held.OpenIDs == nil {
		held.OpenIDs = map[string]string{}
	}
	held.OpenIDs[appID] = openID
	m.Identities[i.ID] = held
	return nil
}

func (m *Memory) Find(_ context.Context, poolID uuid.UUID, issuer, subject string) (*identity.Identity, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	for _, i := range m.Identities {
		if i.PoolID == poolID && i.Issuer == issuer && i.Subject == subject {
			return &i, nil
		}
	}
	return nil, identity.ErrNotFound
}

func (m *Memory) OfUser(_ context.Context, userID uuid.UUID) ([]*identity.Identity, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	var found []*identity.Identity
	for _, i := range m.Identities {
		if i.UserID == userID {
			found = append(found, &i)
		}
	}
	slices.SortFunc(found, func(a, b *identity.Identity) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), a.ID.Compare(b.ID))
	})
	return found, nil
}

func (m *Memory) Delete(_ context.Context, userID, id uuid.UUID) error {
	if m.Err != nil {
		return m.Err
	}
	if m.Identities[id].UserID != userID {
		return identity.ErrNotFound
	}
	delete(m.Identities, id)
	return nil
}

func (m *Memory) DeleteAllOfUser(_ context.Context, userID uuid.UUID) (int64, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	before := len(m.Identities)
	maps.DeleteFunc(m.Identities, func(_ uuid.UUID, i identity.Identity) bool { return i.UserID == userID })
	return int64(before - len(m.Identities)), nil
}

// Flows is the flows the memory holds.
func (m *Memory) Flows() Flows { return Flows{m} }

// Flows implements identity.FlowRepository.
type Flows struct{ m *Memory }

func (f Flows) Add(_ context.Context, flow *identity.Flow) error {
	if f.m.Err != nil {
		return f.m.Err
	}
	f.m.flows[flow.Digest] = *flow
	return nil
}

func (f Flows) Get(_ context.Context, digest [sha256.Size]byte) (*identity.Flow, error) {
	if f.m.Err != nil {
		return nil, f.m.Err
	}
	flow, ok := f.m.flows[digest]
	if !ok {
		return nil, identity.ErrNoFlow
	}
	return &flow, nil
}

func (f Flows) Take(ctx context.Context, digest [sha256.Size]byte) (*identity.Flow, error) {
	flow, err := f.Get(ctx, digest)
	if err == nil {
		delete(f.m.flows, digest)
	}
	return flow, err
}

func (m *Memory) SetSubject(_ context.Context, i *identity.Identity, subject string) error {
	if m.Err != nil {
		return m.Err
	}
	for id, have := range m.Identities {
		if id != i.ID && have.PoolID == i.PoolID && have.Issuer == i.Issuer && have.Subject == subject {
			return identity.ErrTaken
		}
	}
	held, ok := m.Identities[i.ID]
	if !ok {
		return identity.ErrNotFound
	}
	held.Subject = subject
	m.Identities[i.ID] = held
	return nil
}
