package webhook_test

import (
	"testing"

	"github.com/luminyra/ward/api/event"
	"github.com/luminyra/ward/internal/domain/session"
)

// Backends read a session's end reason by the names of package event, so each
// reason ward ends sessions for has its own there.
func TestEveryEndReasonIsPublished(t *testing.T) {
	for reason, published := range map[session.EndReason]event.Reason{
		session.Logout: event.ReasonLogout, session.Revoked: event.ReasonRevoked, session.Replaced: event.ReasonReplaced,
		session.SessionLimit: event.ReasonSessionLimit, session.PasswordChanged: event.ReasonPasswordChanged,
		session.PasswordReset: event.ReasonPasswordReset, session.PasswordRemoved: event.ReasonPasswordRemoved,
		session.TwoFactorEnabled: event.ReasonTwoFactorEnabled, session.UserDisabled: event.ReasonUserDisabled,
		session.UserDeleted: event.ReasonUserDeleted, session.TokenReused: event.ReasonTokenReused, session.Expired: event.ReasonExpired,
	} {
		if string(reason) != string(published) {
			t.Errorf("%s is published as %s", reason, published)
		}
	}
}
