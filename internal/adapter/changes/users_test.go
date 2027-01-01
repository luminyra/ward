package changes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// store is one user, and the transaction and outbox around it.
type store struct {
	user.Repository
	// shared is the apps of the user's pool.
	shared []uuid.UUID
	held   *user.User
	staged []dove.Message
	fail   error
}

func (s *store) AppsOfPool(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return s.shared, nil
}

func (s *store) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *store) Publish(_ context.Context, msgs ...dove.Message) error {
	s.staged = append(s.staged, msgs...)
	return nil
}

func (s *store) Add(_ context.Context, u *user.User) error {
	s.held = u
	return s.fail
}

func (s *store) Lock(context.Context, uuid.UUID) (*user.User, error) {
	if s.held == nil {
		return nil, user.ErrNotFound
	}
	return s.held, nil
}

func (s *store) Update(_ context.Context, _ uuid.UUID, fn func(*user.User) error) error {
	c := *s.held
	if err := fn(&c); err != nil {
		return err
	}
	s.held = &c
	return s.fail
}

func (s *store) Delete(context.Context, uuid.UUID) error { return s.fail }

type body struct {
	Type      string
	Timestamp time.Time
	Data      struct {
		AppID  uuid.UUID
		UserID uuid.UUID
		User   struct {
			UserID        uuid.UUID
			Email         string
			EmailVerified bool
			DisplayName   string
			Picture       string
			Disabled      bool
		}
	}
}

func decode(t *testing.T, m dove.Message) body {
	t.Helper()
	var b body
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUsersStagesWhatAnAppCanSee(t *testing.T) {
	shop, blog := uuid.NewV7(), uuid.NewV7()
	s := &store{shared: []uuid.UUID{shop, blog}}
	users := changes.NewUsers(s, unitOf(s, s, s), clock.Fixed(now))
	ctx := context.Background()
	email, err := user.ParseEmail("ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Register(uuid.NewV7(), shop, email.Identifier(), "Ada", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	change := func(fn func(*user.User) error) {
		t.Helper()
		if err := users.Update(ctx, u.ID(), fn); err != nil {
			t.Fatal(err)
		}
	}
	if err := users.Add(ctx, u); err != nil {
		t.Fatal(err)
	}
	change(func(u *user.User) error { return u.ChangePassword("another hash") })
	change(func(u *user.User) error { u.VerifyEmail(now); return nil })
	change(func(u *user.User) error { u.VerifyEmail(now); return nil })
	change(func(u *user.User) error { u.SetPicture("ada.png"); return nil })
	change(func(u *user.User) error { u.Disable(user.Disabling{}); return nil })
	if err := users.Delete(ctx, u.ID()); err != nil {
		t.Fatal(err)
	}

	var kinds []string
	for i, m := range s.staged {
		// Every app of the pool hears of every change.
		b, appID := decode(t, m), s.shared[i%2]
		if i%2 == 0 {
			kinds = append(kinds, b.Type)
		}
		if m.Topic != webhook.Topic || m.Key != u.ID().String() || m.Headers["ward-app-id"] != appID.String() ||
			!b.Timestamp.Equal(now) || b.Data.AppID != appID || b.Data.User.UserID != u.ID() || b.Data.UserID != u.ID() {
			t.Fatalf("%s: %+v %+v", b.Type, m, b)
		}
		if b.Type == string(event.UserDeleted) {
			if want := fmt.Sprintf(`"data":{"appId":%q,"userId":%q,"user":{"userId":%q}}}`, appID, u.ID(), u.ID()); !strings.HasSuffix(string(m.Payload), want) {
				t.Fatalf("a deleted user leaves more than an ID: %s", m.Payload)
			}
		} else if b.Data.User.Email != "ada@example.test" || b.Data.User.DisplayName != "Ada" || strings.Contains(string(m.Payload), "hone") {
			t.Fatalf("%s: %s", b.Type, m.Payload)
		}
	}
	if got := strings.Join(kinds, " "); got != "user.created user.updated user.updated user.updated user.deleted" {
		t.Fatalf("staged %s", got)
	}
	if strings.Contains(string(s.staged[2].Payload), "picture") {
		t.Fatalf("a user without a picture: %s", s.staged[2].Payload)
	}
	for _, i := range []int{4, 6} {
		if got := decode(t, s.staged[i]).Data.User.Picture; got != "ada.png" {
			t.Fatalf("event %d has the picture %q", i, got)
		}
	}
	verified, disabled := decode(t, s.staged[2]).Data.User, decode(t, s.staged[6]).Data.User
	if !verified.EmailVerified || verified.Disabled || !disabled.Disabled {
		t.Fatalf("verified %+v, disabled %+v", verified, disabled)
	}
}

func TestUsersStagesNothingForAFailedChange(t *testing.T) {
	boom := errors.New("boom")
	claims := []user.Claim{{Identifier: user.RestoreEmail("ada@example.test").Identifier()}}
	u := user.Restore(uuid.NewV7(), uuid.NewV7(), claims, "", "hash", user.Active, now)
	s := &store{fail: boom, shared: []uuid.UUID{uuid.NewV7()}}
	users := changes.NewUsers(s, unitOf(s, s, s), clock.Fixed(now))
	ctx := context.Background()
	for name, err := range map[string]error{
		"add":    users.Add(ctx, u),
		"update": users.Update(ctx, u.ID(), func(u *user.User) error { u.Disable(user.Disabling{}); return nil }),
		"fn":     users.Update(ctx, u.ID(), func(*user.User) error { return boom }),
		"delete": users.Delete(ctx, u.ID()),
	} {
		if !errors.Is(err, boom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.held = nil
	if err := users.Delete(ctx, u.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("delete of an unknown user: %v", err)
	}
	if len(s.staged) != 0 {
		t.Fatalf("staged %+v", s.staged)
	}
}
