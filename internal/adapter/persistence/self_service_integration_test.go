//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestUsersListChangeAddressAndDelete(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	bob := newUser(t, db, shop.ID(), "bob@example.test")
	newUser(t, db, blog.ID(), "cat@example.test")
	repo := persistence.NewUserRepository(db)

	ids := func(page user.Page) []uuid.UUID {
		t.Helper()
		users, err := repo.List(ctx, shop.ID(), page)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, u := range users {
			ids = append(ids, u.ID())
		}
		return ids
	}
	for name, tc := range map[string]struct {
		page user.Page
		want []uuid.UUID
	}{
		"all":             {user.Page{Limit: 10}, []uuid.UUID{ada.ID(), bob.ID()}},
		"first":           {user.Page{Limit: 1}, []uuid.UUID{ada.ID()}},
		"after the first": {user.Page{Limit: 10, After: ada.ID()}, []uuid.UUID{bob.ID()}},
		"by address":      {user.Page{Limit: 10, Identifier: user.RestoreEmail("BOB@example.test").Identifier()}, []uuid.UUID{bob.ID()}},
		"another app's":   {user.Page{Limit: 10, Identifier: user.RestoreEmail("cat@example.test").Identifier()}, nil},
	} {
		if got := ids(tc.page); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}

	move := func(id uuid.UUID, address string) error {
		email, _ := user.ParseEmail(address)
		return repo.Update(ctx, id, func(u *user.User) error {
			u.ChangeEmail(email, time.Now())
			return nil
		})
	}
	if err := move(ada.ID(), "BOB@example.test"); !errors.Is(err, user.ErrEmailTaken) {
		t.Fatalf("got %v, want ErrEmailTaken", err)
	}
	if err := move(ada.ID(), "countess@example.test"); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.Get(ctx, ada.ID()); err != nil || got.Email().String() != "countess@example.test" || !got.EmailVerified() {
		t.Fatalf("got %v, %v", got, err)
	}

	// Deleting a user takes their sessions and links along.
	sessions, tokens := persistence.NewSessionRepository(db), persistence.NewLinkTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	s, _ := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, session.Policy{Idle: time.Hour, Lifetime: time.Hour})
	if err := sessions.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	link, plain := user.IssueLinkToken(ada.ID(), user.ResetPassword, now)
	if err := tokens.Replace(ctx, link); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := sessions.Get(ctx, s.ID()); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("the session survived: %v", err)
	}
	if _, err := tokens.Find(ctx, seal.HashOpaqueToken(plain), user.ResetPassword); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("the link survived: %v", err)
	}
	if err := repo.Delete(ctx, ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
}

func TestEmailChangeTokens(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	ada := newUser(t, db, newApp(t, db).ID(), "ada@example.test")
	repo := persistence.NewLinkTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	email, _ := user.ParseEmail("countess@example.test")

	change, plain := user.IssueEmailChangeToken(ada.ID(), email, now)
	reset, resetPlain := user.IssueLinkToken(ada.ID(), user.ResetPassword, now)
	for _, tok := range []*user.LinkToken{change, reset} {
		if err := repo.Replace(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.Find(ctx, seal.HashOpaqueToken(plain), user.ChangeEmail)
	if err != nil || got.NewEmail().String() != "countess@example.test" {
		t.Fatalf("got %v, %v", got, err)
	}
	if err := repo.DeleteAllOfUser(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	for p, purpose := range map[string]user.Purpose{plain: user.ChangeEmail, resetPlain: user.ResetPassword} {
		if _, err := repo.Find(ctx, seal.HashOpaqueToken(p), purpose); !errors.Is(err, user.ErrInvalidLinkToken) {
			t.Errorf("a %s link survived: %v", purpose, err)
		}
	}
}

func TestOwnSessionQueries(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	bob := newUser(t, db, shop.ID(), "bob@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	start := func(userID uuid.UUID, at time.Time) uuid.UUID {
		t.Helper()
		s, _ := session.Start(uuid.NewV7(), shop.ID(), userID, at, policy)
		if err := repo.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s.ID()
	}
	start(ada.ID(), now.Add(-3*time.Hour)) // expired
	first, second, third := start(ada.ID(), now), start(ada.ID(), now), start(ada.ID(), now)
	bobs := start(bob.ID(), now)
	open := func() []uuid.UUID {
		t.Helper()
		found, err := repo.OpenOfUser(ctx, ada.ID(), now)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, s := range found {
			ids = append(ids, s.ID())
		}
		return ids
	}
	if got := open(); !slices.Equal(got, []uuid.UUID{first, second, third}) {
		t.Fatalf("open %v", got)
	}
	if got, err := repo.Get(ctx, first); err != nil || got.UserID() != ada.ID() || !got.Open(now) {
		t.Fatalf("get: %v", err)
	}
	if _, err := repo.Get(ctx, uuid.NewV7()); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := repo.End(ctx, ada.ID(), bobs, now, session.Revoked); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("ending another user's session: %v", err)
	}
	if ended, err := repo.End(ctx, ada.ID(), first, now, session.Revoked); err != nil || ended.ID() != first || ended.EndReason() != session.Revoked {
		t.Fatalf("end: %v", err)
	}
	if _, err := repo.End(ctx, ada.ID(), first, now, session.Revoked); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("ending twice: %v", err)
	}
	// Only open sessions end: the expired one is left for housekeeping.
	ended, err := repo.EndAllOfUser(ctx, ada.ID(), third, now, session.PasswordChanged)
	if err != nil || len(ended) != 1 || ended[0].ID() != second || ended[0].EndReason() != session.PasswordChanged {
		t.Fatalf("end all: %v, %v", ended, err)
	}
	if got := open(); !slices.Equal(got, []uuid.UUID{third}) {
		t.Fatalf("open %v, want only the kept one", got)
	}
}

// Deleting an app removes everything it owns, and only when confirmed.
func TestAppDelete(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop, blog := newApp(t, db, "https://shop.example.com"), newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	cat := newUser(t, db, blog.ID(), "cat@example.test")
	apps, users := persistence.NewAppRepository(db), persistence.NewUserRepository(db)

	refused := errors.New("not confirmed")
	if err := apps.Delete(ctx, shop.ID(), func(*app.App) error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("got %v", err)
	}
	if _, err := users.Get(ctx, ada.ID()); err != nil {
		t.Fatalf("a refused delete removed users: %v", err)
	}
	confirm := func(a *app.App) error {
		if a.Name() != "Shop" {
			return refused
		}
		return nil
	}
	if err := apps.Delete(ctx, shop.ID(), confirm); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Get(ctx, shop.ID()); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := users.Get(ctx, ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := users.Get(context.WithoutCancel(ctx), cat.ID()); err != nil {
		t.Fatalf("another app lost a user: %v", err)
	}
	if err := apps.Delete(ctx, shop.ID(), confirm); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
}

// A sign-in holds its user while it stores a session, which needs the app. A
// delete that took the app first would deadlock with it.
func TestAppDeleteWaitsForASignIn(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	apps, users := persistence.NewAppRepository(db), persistence.NewUserRepository(db)
	sessions := persistence.NewSessionRepository(db)

	deleted := make(chan error, 1)
	signIns, confirms := 0, 0
	err := db.Tx(ctx, func(txCtx context.Context) error {
		signIns++
		if _, err := users.Lock(txCtx, ada.ID()); err != nil {
			return err
		}
		if signIns == 1 {
			pid, err := backendPID(txCtx, db)
			if err != nil {
				return err
			}
			go func() {
				deleted <- apps.Delete(ctx, shop.ID(), func(*app.App) error {
					confirms++
					return nil
				})
			}()
			waitForLock(t, db, pid, nil) // for the delete to block
		}
		s, _ := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), time.Now(), session.Policy{Idle: time.Hour, Lifetime: time.Hour})
		return sessions.Add(txCtx, s)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if signIns != 1 || confirms != 1 {
		t.Fatalf("the sign-in ran %d times and the delete %d: they deadlocked", signIns, confirms)
	}
}

func TestEventsAndSessionClients(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	events := persistence.NewEventRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	client := activity.Client{IP: "203.0.113.7", UserAgent: "browser"}
	from := activity.WithClient(ctx, client)

	var added []*activity.Event
	for i, kind := range []activity.Kind{activity.Registered, activity.SignedIn, activity.SignedOut} {
		e := activity.NewEvent(from, ada.ID(), kind, now.Add(time.Duration(i)*time.Hour))
		if err := events.Add(ctx, e); err != nil {
			t.Fatal(err)
		}
		added = append(added, e)
	}
	list := func(page activity.Page) []activity.Kind {
		t.Helper()
		found, err := events.ListOfUser(ctx, ada.ID(), page)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []activity.Kind
		for _, e := range found {
			if e.Client != client || e.UserID != ada.ID() {
				t.Fatalf("got %+v", e)
			}
			kinds = append(kinds, e.Kind)
		}
		return kinds
	}
	if got := list(activity.Page{Limit: 10}); !slices.Equal(got, []activity.Kind{activity.SignedOut, activity.SignedIn, activity.Registered}) {
		t.Fatalf("all: %v", got)
	}
	if got := list(activity.Page{Limit: 1, Before: added[2].ID}); !slices.Equal(got, []activity.Kind{activity.SignedIn}) {
		t.Fatalf("a page: %v", got)
	}
	if n, err := events.DeleteBefore(ctx, now.Add(time.Minute)); err != nil || n != 1 {
		t.Fatalf("forgot %d: %v", n, err)
	}

	sessions := persistence.NewSessionRepository(db)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	s, first := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	s.Seen(client, now)
	if err := sessions.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	moved := activity.Client{IP: "198.51.100.9", UserAgent: "browser"}
	if err := sessions.UpdateByToken(ctx, seal.HashOpaqueToken(first), func(_ context.Context, found *session.Session, _ session.Presented) error {
		if found.Client() != client || !found.LastUsedAt().Equal(now) {
			t.Fatalf("stored %+v", found.Client())
		}
		found.Seen(moved, now.Add(time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := sessions.Get(ctx, s.ID())
	if err != nil || got.Client() != moved || !got.LastUsedAt().Equal(now.Add(time.Minute)) {
		t.Fatalf("got %v", err)
	}
	// A session from before clients were recorded was last used when started.
	if _, err := db.Exec(ctx, `UPDATE sessions SET last_used_at = NULL, ip = '', user_agent = ''`, cask.Args{}); err != nil {
		t.Fatal(err)
	}
	if got, err := sessions.Get(ctx, s.ID()); err != nil || !got.LastUsedAt().Equal(now) || got.Client() != (activity.Client{}) {
		t.Fatalf("got %v", err)
	}

	if err := persistence.NewUserRepository(db).Delete(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	if got := list(activity.Page{Limit: 10}); got != nil {
		t.Fatalf("a deleted user's events survived: %v", got)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := events.ListOfUser(gone, ada.ID(), activity.Page{Limit: 1}); err == nil {
		t.Fatal("a database failure was hidden")
	}
	if _, err := events.DeleteBefore(gone, now); err == nil {
		t.Fatal("a database failure was hidden")
	}
}
