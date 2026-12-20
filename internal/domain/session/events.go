package session

import (
	"time"
	"uuid"

	"github.com/luminyra/writ"
)

// The names of the domain events of sessions, which are also the types of
// the events that announce them.
const (
	EndedEvent             = "session.ended"
	PushTokensChangedEvent = "session.push_tokens_changed"
)

// Ended is the domain event of a session that ended, for whatever reason.
// Its aggregate is the session's ID.
type Ended struct {
	writ.EventMeta
	AppID, UserID uuid.UUID
	Reason        EndReason
	EndedAt       time.Time
	Device        Device
}

// Ended returns the domain event of s, which ended, at now.
func (s *Session) Ended(now time.Time) *Ended {
	e := &Ended{
		Name: EndedEvent, Aggregate: s.ID().String(), At: now,
		AppID: s.AppID(), UserID: s.UserID(), Reason: s.EndReason(), Device: s.Device(),
	}
	if s.EndedAt() != nil {
		e.EndedAt = *s.EndedAt()
	}
	return e
}

// PushTokensChanged is the domain event of an open session whose push
// tokens changed. Its aggregate is the session's ID.
type PushTokensChanged struct {
	writ.EventMeta
	PushChange
}

// Event returns the domain event of the change, at now.
func (c PushChange) Event(now time.Time) *PushTokensChanged {
	return &PushTokensChanged{
		Name: PushTokensChangedEvent, Aggregate: c.SessionID.String(), At: now,
		PushChange: c,
	}
}
