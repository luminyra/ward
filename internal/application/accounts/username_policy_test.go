package accounts_test

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

const year = 365 * 24 * time.Hour

// openUntil is a session of who that ends at the time.
func openUntil(who session.Identity, end time.Time) *session.Session {
	return session.Restore(who.SessionID, who.AppID, who.UserID, now, end, nil, [sha256.Size]byte{}, end)
}

func (w *world) limitUsernames(t *testing.T, p user.UsernamePolicy) {
	t.Helper()
	if err := w.app.SetUsernamePolicy(p); err != nil {
		t.Fatal(err)
	}
}

func TestUsernameChangeInterval(t *testing.T) {
	w := newWorld(t)
	w.limitUsernames(t, user.UsernamePolicy{ChangeInterval: year})
	_, who := w.signedIn()
	set := func(at time.Time, username, password string) error {
		// The session lasts for as long as the test needs.
		w.open[who.SessionID] = openUntil(who, at.Add(time.Hour))
		_, err := w.serviceAt(at).SetUsername(t.Context(), who, username, password)
		return err
	}
	// The first one is free, and starts the interval.
	if err := set(now, "countess", "old password"); err != nil {
		t.Fatal(err)
	}
	// The refusal says when, and comes before the password counts as a guess.
	guesses := len(w.guessed)
	recent, ok := errors.AsType[*user.UsernameChangedRecentlyError](set(now.Add(year-time.Second), "lovelace", "wrong password"))
	if !ok || !recent.Next.Equal(now.Add(year)) || len(w.guessed) != guesses {
		t.Fatalf("a change too soon: %v, %d guesses", recent, len(w.guessed)-guesses)
	}
	// Another case is a change as well, and the same name is none.
	if _, ok := errors.AsType[*user.UsernameChangedRecentlyError](set(now.Add(time.Hour), "Countess", "old password")); !ok {
		t.Fatal("the case changed too soon")
	}
	if err := set(now.Add(time.Hour), "countess", "old password"); err != nil {
		t.Fatalf("the same name: %v", err)
	}
	if err := set(now.Add(year), "lovelace", "old password"); err != nil {
		t.Fatal(err)
	}
	if next := w.users[who.UserID].NextUsernameChange(w.app.UsernamePolicy()); !next.Equal(now.Add(2 * year)) {
		t.Fatalf("the next change is at %v", next)
	}
	// Without the policy nobody waits.
	w.limitUsernames(t, user.UsernamePolicy{})
	if err := set(now.Add(year+time.Second), "ada", "old password"); err != nil {
		t.Fatal(err)
	}
}

// A username that was chosen at sign-up starts the interval, and one that the
// operator gave does not.
func TestGivenUsernamesMayBeChanged(t *testing.T) {
	w := newWorld(t)
	w.limitUsernames(t, user.UsernamePolicy{ChangeInterval: year, Reserved: []string{"admin"}})
	if err := w.app.SetSignUp([]user.Kind{user.UsernameKind}); err != nil {
		t.Fatal(err)
	}
	policy := w.app.UsernamePolicy()
	register := accounts.Registration{AppID: w.app.ID(), Username: "Admin", Password: "correct horse battery"}
	if err := w.service().Register(t.Context(), register); !errors.Is(err, user.ErrUsernameReserved) || len(w.users) != 0 {
		t.Fatalf("signed up with a reserved name: %v", err)
	}
	register.Username = "countess"
	if err := w.service().Register(t.Context(), register); err != nil {
		t.Fatal(err)
	}
	if next := only(w).NextUsernameChange(policy); !next.Equal(now.Add(year)) {
		t.Fatalf("after sign-up the next change is at %v", next)
	}
	given, err := w.operator().Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Username: "admin", Password: "correct horse battery"})
	if err != nil || !given.NextUsernameChange(policy).IsZero() {
		t.Fatalf("the operator's: %v", err)
	}
}

func TestReservedUsernames(t *testing.T) {
	w := newWorld(t)
	who := w.signedInByName(t, "official")
	w.limitUsernames(t, user.UsernamePolicy{Reserved: []string{"admin", "official"}})
	if _, err := w.service().SetUsername(t.Context(), who, "ADMIN", "old password"); !errors.Is(err, user.ErrUsernameReserved) {
		t.Fatalf("got %v, want ErrUsernameReserved", err)
	}
	// Whoever has a name keeps it when it is reserved later.
	if u, err := w.service().SetUsername(t.Context(), who, "Official", "old password"); err != nil || u.Username() != "Official" {
		t.Fatalf("another case of their own: %v", err)
	}
}

// Accounts made without a username are given one, which is no choice of the
// user's, and so are those made before the pool gave any.
func TestUsernamesAreGiven(t *testing.T) {
	w := newWorld(t)
	old := w.register("old@example.test", user.Active, true)
	policy := user.UsernamePolicy{ChangeInterval: year, GivenPrefix: "shop_"}
	w.limitUsernames(t, policy)
	given := func(u *user.User) bool {
		return strings.HasPrefix(u.Username(), "shop_") && len(u.Username()) == len("shop_")+8 && u.NextUsernameChange(policy).IsZero()
	}
	if err := w.service().Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "ada@example.test", Password: "correct horse battery"}); err != nil {
		t.Fatal(err)
	}
	for id, u := range w.users {
		if id != old.ID() && (!given(u) || u.Email().String() != "ada@example.test") {
			t.Errorf("signed up as %q", u.Username())
		}
	}
	made, err := w.operator().Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Phone: "+8613800138000"})
	if err != nil || !given(made) {
		t.Errorf("the operator's: %v", err)
	}
	named, err := w.operator().Create(t.Context(), accounts.NewUser{AppID: w.app.ID(), Email: "grace@example.test", Username: "grace"})
	if err != nil || named.Username() != "grace" {
		t.Errorf("a chosen one: %v", err)
	}

	if w.users[old.ID()].Username() != "" {
		t.Fatal("named too soon")
	}
	if err := w.operator().GiveUsername(t.Context(), w.app.ID(), old.ID()); err != nil || !given(w.users[old.ID()]) {
		t.Fatalf("an account from before: %v", err)
	}
	first := w.users[old.ID()].Username()
	if err := w.operator().GiveUsername(t.Context(), w.app.ID(), old.ID()); err != nil || w.users[old.ID()].Username() != first {
		t.Errorf("named again: %v", err)
	}
	if err := w.operator().GiveUsername(t.Context(), w.app.ID(), uuid.NewV7()); err != nil {
		t.Errorf("who is gone: %v", err)
	}
}
