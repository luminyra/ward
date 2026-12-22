package app

import (
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// ConsoleID is the ID of ward's own app, the one its web console signs
// administrators in to. It is the same in every ward, so that ward and the
// console know the app without being told; `ward bootstrap` creates it.
var ConsoleID = uuid.MustParse("77617264-0000-8000-8000-636f6e736f6c")

// NewConsole creates the app of ward's web console, under the ID, which is
// ConsoleID unless the configuration names another.
func NewConsole(id uuid.UUID, now time.Time) (*App, error) { return New(id, "ward", now) }

// signUpOf is what a new app signs up by: an email address, but for the
// console, whose accounts its administrators create.
func signUpOf(id uuid.UUID) []user.Kind {
	if id == ConsoleID {
		return nil
	}
	return []user.Kind{user.EmailKind}
}
