package app

import (
	"time"
	"uuid"

	"github.com/luminyra/writ"
)

// DeletedEvent is the name of the domain event of a deleted app, which is also
// the type of the event that announces it.
const DeletedEvent = "app.deleted"

// Deleted is the domain event of an app that was deleted, with its sessions,
// machines and keys, and its users unless another app shares them. Its
// aggregate is the app's ID.
type Deleted struct {
	writ.EventMeta
	AppID uuid.UUID
}

// NewDeleted returns the domain event of the app id, deleted at now.
func NewDeleted(id uuid.UUID, now time.Time) *Deleted {
	return &Deleted{Name: DeletedEvent, Aggregate: id.String(), At: now, AppID: id}
}
