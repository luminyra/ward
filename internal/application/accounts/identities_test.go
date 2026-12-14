package accounts_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestIdentities(t *testing.T) {
	w := newWorld(t)
	u, who := w.signedIn()
	s := w.service()
	google := identity.External{Provider: "google", Issuer: "https://accounts.google.com", Subject: "g", Email: "a@work.test"}

	for range 2 {
		if err := s.LinkIdentity(t.Context(), w.app.ID(), u.ID(), google); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := s.ListIdentities(t.Context(), who)
	if err != nil || len(listed) != 1 || listed[0].Email != "a@work.test" {
		t.Fatalf("got %v, %v", listed, err)
	}
	if len(w.mail) != 1 || w.mail[0].Template != accounts.IdentityLinkedMail || len(w.events) != 1 || w.events[0].Kind != activity.IdentityLinked {
		t.Fatalf("connected twice: %d mails, %d events", len(w.mail), len(w.events))
	}

	other := w.register("grace@example.test", user.Active, true)
	if err := s.LinkIdentity(t.Context(), w.app.ID(), other.ID(), google); !errors.Is(err, identity.ErrTaken) {
		t.Errorf("another's: %v", err)
	}
	unproven := w.register("eve@example.test", user.Active, false)
	if err := s.LinkIdentity(t.Context(), w.app.ID(), unproven.ID(), identity.External{Issuer: google.Issuer, Subject: "e"}); !errors.Is(err, user.ErrEmailUnverified) {
		t.Errorf("an unproven account: %v", err)
	}
	if err := s.LinkIdentity(t.Context(), w.other.ID(), u.ID(), google); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("through an app of another pool: %v", err)
	}
	for i := range identity.MaxPerUser - 1 {
		if err := s.LinkIdentity(t.Context(), w.app.ID(), u.ID(), identity.External{Issuer: google.Issuer, Subject: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LinkIdentity(t.Context(), w.app.ID(), u.ID(), identity.External{Issuer: google.Issuer, Subject: "more"}); !errors.Is(err, identity.ErrTooMany) {
		t.Errorf("one more than the most: %v", err)
	}

	w.mail, w.events = nil, nil
	id := listed[0].ID.String()
	if err := s.RemoveIdentity(t.Context(), who, id, "wrong password"); !errors.Is(err, user.ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	if err := s.RemoveIdentity(t.Context(), who, id, "old password"); err != nil {
		t.Fatal(err)
	}
	if len(w.mail) != 1 || w.mail[0].Template != accounts.IdentityRemovedMail ||
		!slices.ContainsFunc(w.events, func(e *activity.Event) bool { return e.Kind == activity.IdentityRemoved }) {
		t.Fatalf("removed: %d mails", len(w.mail))
	}
	for _, gone := range []string{id, "nope", uuid.NewV7().String()} {
		if err := s.RemoveIdentity(t.Context(), who, gone, "old password"); !errors.Is(err, identity.ErrNotFound) {
			t.Errorf("remove %s: %v", gone, err)
		}
	}
	if handle, err := s.Handle(t.Context(), u.ID()); err != nil || handle != "ada@example.test" {
		t.Errorf("got %q, %v", handle, err)
	}
	if _, err := s.Handle(t.Context(), uuid.NewV7()); err == nil {
		t.Error("a user that is not")
	}
}

// A session started today on an old sign-on counts from the sign-in, so a user
// without a password is asked to sign in again before they remove a way in.
func TestRemovingAnIdentityCountsFromTheSignIn(t *testing.T) {
	w := newWorld(t)
	u, who := w.signedIn()
	w.users[u.ID()] = user.Restore(u.ID(), u.PoolID(), u.Claims(), "", "", user.Active, now)
	w.open[who.SessionID].AuthenticatedOn(now.Add(-accounts.RecentSignIn - time.Minute))
	err := w.service().RemoveIdentity(t.Context(), who, uuid.NewV7().String(), "")
	if !errors.Is(err, session.ErrReauthenticate) {
		t.Fatalf("got %v", err)
	}
}

func TestResetFactorsDisconnectsProviders(t *testing.T) {
	w := newWorld(t)
	ada, who := w.signedIn()
	google := identity.External{Provider: "google", Issuer: "https://accounts.google.com", Subject: "g"}
	if err := w.service().LinkIdentity(t.Context(), w.app.ID(), ada.ID(), google); err != nil {
		t.Fatal(err)
	}
	w.mail, w.events = nil, nil
	w.links.Err = errors.New("database down")
	if _, err := w.operator().ResetFactors(t.Context(), w.app.ID(), ada.ID()); !errors.Is(err, w.links.Err) {
		t.Fatalf("got %v", err)
	}
	w.links.Err = nil
	if _, err := w.operator().ResetFactors(t.Context(), w.app.ID(), ada.ID()); err != nil {
		t.Fatal(err)
	}
	if listed, err := w.service().ListIdentities(t.Context(), who); err != nil || len(listed) != 0 {
		t.Fatalf("still connected: %v, %v", listed, err)
	}
	if got := w.sent(); !slices.Equal(got, []string{"identity_removed ada@example.test"}) {
		t.Errorf("mailed %v", got)
	}
	if got := w.happened(); !slices.Equal(got, []activity.Kind{activity.FactorsReset}) {
		t.Errorf("recorded %v", got)
	}
}
