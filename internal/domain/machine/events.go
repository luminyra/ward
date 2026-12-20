package machine

import (
	"time"
	"uuid"

	"github.com/luminyra/writ"
)

// The names of the domain events of machines, which are also the types of
// the events that announce them.
const (
	CreatedEvent = "machine.created"
	UpdatedEvent = "machine.updated"
	DeletedEvent = "machine.deleted"
)

// Changed is the domain event of a machine that was created, updated in a
// way its Snapshot shows, or deleted. Its aggregate is the machine's ID.
type Changed struct {
	writ.EventMeta
	AppID uuid.UUID
	// Machine is the machine as it is after the change, or was before being
	// deleted.
	Machine Snapshot
}

// Snapshot is what the machine's app sees of it. A change of its keys or
// grants alone is no news.
type Snapshot struct {
	// PublicID is the machine's ID as tokens carry it.
	PublicID string
	Kind     string
	Name     string
	// OwnerID and OrgID are zero for none.
	OwnerID  uuid.UUID
	OrgID    uuid.UUID
	Disabled bool
}

// Snapshot returns what the machine's app sees of m.
func (m *Machine) Snapshot() Snapshot {
	return Snapshot{PublicID: m.PublicID(), Kind: m.Kind(), Name: m.Name(), OwnerID: m.OwnerID(), OrgID: m.OrgID(), Disabled: m.Disabled()}
}

// Changed returns the domain event of name, one of CreatedEvent,
// UpdatedEvent and DeletedEvent, about m as it is, at now.
func (m *Machine) Changed(name string, now time.Time) *Changed {
	return &Changed{Name: name, Aggregate: m.ID().String(), At: now, AppID: m.AppID(), Machine: m.Snapshot()}
}
