package user

import (
	"time"
	"uuid"

	"github.com/luminyra/writ"
)

// The names of the domain events of users, which are also the types of the
// events that announce them.
const (
	CreatedEvent = "user.created"
	UpdatedEvent = "user.updated"
	DeletedEvent = "user.deleted"
)

// Changed is the domain event of a user who was created, updated in a way
// their Snapshot shows, or deleted. Its aggregate is the user's ID.
type Changed struct {
	writ.EventMeta
	PoolID uuid.UUID
	// User is the user as they are after the change, or were before being
	// deleted.
	User Snapshot
}

// Snapshot is what the apps of a user's pool see of the user. A change that
// leaves it as it was, such as of the password, is no news to them.
type Snapshot struct {
	ID            uuid.UUID
	Email         string
	EmailVerified bool
	Username      string
	Phone         string
	PhoneVerified bool
	DisplayName   string
	Picture       Picture
	Disabled      bool
	// Disabling is zero unless Disabled.
	Disabling Disabling
}

// Snapshot returns what the apps of the user's pool see of u.
func (u *User) Snapshot() Snapshot {
	return Snapshot{
		ID: u.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(), Username: u.Username(),
		Phone: u.Phone(), PhoneVerified: u.PhoneVerified(), DisplayName: u.DisplayName(), Picture: u.Picture(),
		Disabled: !u.CanSignIn(), Disabling: u.Disabling(),
	}
}

// Changed returns the domain event of name, one of CreatedEvent,
// UpdatedEvent and DeletedEvent, about u as it is, at now.
func (u *User) Changed(name string, now time.Time) *Changed {
	return &Changed{Name: name, Aggregate: u.ID().String(), At: now, PoolID: u.PoolID(), User: u.Snapshot()}
}
