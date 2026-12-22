//go:build integration

package ward

import (
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/session"
)

// A session that ended between authenticating the token and reading the
// session is denied, a 401, rather than failing the request with a 503.
func TestAuthzActorEndedSession(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS).Pool()
	who := session.Identity{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7()}
	if _, err := authzActor(t.Context(), db, who); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("ended session: %v", err)
	}
}
