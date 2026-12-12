package command_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// store keeps apps and keys in memory. Updates work on the stored value, so
// a failed update would leave changes behind; the tests below check results,
// not rollback, which the PostgreSQL tests cover.
type store struct {
	apps map[uuid.UUID]*app.App
	keys map[uuid.UUID]*app.SecretKey
	err  error
}

func newStore() *store {
	return &store{apps: map[uuid.UUID]*app.App{}, keys: map[uuid.UUID]*app.SecretKey{}}
}

func (s *store) Add(_ context.Context, a *app.App) error {
	if s.err != nil {
		return s.err
	}
	s.apps[a.ID()] = a
	return nil
}

func (s *store) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if a, ok := s.apps[id]; ok {
		return a, nil
	}
	return nil, app.ErrNotFound
}

func (s *store) Update(ctx context.Context, id uuid.UUID, fn func(*app.App) error) error {
	a, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	return fn(a)
}

type keyStore struct{ *store }

func (s keyStore) Add(_ context.Context, k *app.SecretKey) error {
	if s.err != nil {
		return s.err
	}
	s.keys[k.ID()] = k
	return nil
}

func (s keyStore) Update(_ context.Context, appID, keyID uuid.UUID, fn func(*app.SecretKey) error) error {
	k, ok := s.keys[keyID]
	if !ok || k.AppID() != appID {
		return app.ErrSecretKeyNotFound
	}
	return fn(k)
}

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func TestAppCommands(t *testing.T) {
	s := newStore()
	keys := keyStore{s}
	ctx := t.Context()
	c := clock.Fixed(now)

	create := command.NewCreateAppHandler(s, c)
	a, err := create.Handle(ctx, command.CreateAppCommand{Name: "Shop"})
	if err != nil || a.Name() != "Shop" || !a.CreatedAt().Equal(now) || s.apps[a.ID()] != a {
		t.Fatalf("create: %v", err)
	}
	if _, err := create.Handle(ctx, command.CreateAppCommand{Name: " "}); err == nil {
		t.Fatal("an app without a name was created")
	}

	origins := command.NewSetAllowedOriginsHandler(s)
	got, err := origins.Handle(ctx, command.SetAllowedOriginsCommand{AppID: a.ID().String(), Origins: []string{"https://shop.example.com"}})
	if err != nil || !slices.Equal(got.AllowedOrigins(), []app.Origin{"https://shop.example.com"}) {
		t.Fatalf("set origins: %v", err)
	}
	if _, err := origins.Handle(ctx, command.SetAllowedOriginsCommand{AppID: a.ID().String(), Origins: []string{"ftp://x"}}); err == nil {
		t.Fatal("an invalid origin was accepted")
	}

	links := command.NewSetEmailLinksHandler(s)
	got, err = links.Handle(ctx, command.SetEmailLinksCommand{AppID: a.ID().String(), VerifyEmail: "https://shop.example.com/verify"})
	if err != nil || got.EmailLinks() != (app.EmailLinks{VerifyEmail: "https://shop.example.com/verify"}) {
		t.Fatalf("set links: %v", err)
	}
	if _, err := links.Handle(ctx, command.SetEmailLinksCommand{AppID: a.ID().String(), ResetPassword: "ftp://x"}); err == nil {
		t.Fatal("an invalid link was accepted")
	}
	if _, err := links.Handle(ctx, command.SetEmailLinksCommand{AppID: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("links were set on a malformed app ID")
	}
	if _, err := links.Handle(ctx, command.SetEmailLinksCommand{AppID: uuid.NewV7().String()}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("links were set on an unknown app")
	}

	issue := command.NewCreateSecretKeyHandler(s, keys, c)
	created, err := issue.Handle(ctx, command.CreateSecretKeyCommand{AppID: a.ID().String()})
	if err != nil || created.Key.AppID() != a.ID() {
		t.Fatalf("create key: %v", err)
	}
	if digest, _ := app.DigestOf(created.Secret); digest != created.Key.Digest() {
		t.Fatal("the returned secret does not match the stored digest")
	}

	revoke := command.NewRevokeSecretKeyHandler(s, keys, c)
	revoked, err := revoke.Handle(ctx, command.RevokeSecretKeyCommand{AppID: a.ID().String(), KeyID: created.Key.ID().String()})
	if err != nil || revoked.RevokedAt() == nil || !revoked.RevokedAt().Equal(now) {
		t.Fatalf("revoke: %v", err)
	}

	other, _ := create.Handle(ctx, command.CreateAppCommand{Name: "Blog"})
	for name, err := range map[string]error{
		"origins of unknown app": second(origins.Handle(ctx, command.SetAllowedOriginsCommand{AppID: "nope"})),
		"key for unknown app":    second(issue.Handle(ctx, command.CreateSecretKeyCommand{AppID: uuid.NewV7().String()})),
		"key for malformed app":  second(issue.Handle(ctx, command.CreateSecretKeyCommand{AppID: "nope"})),
		"revoke for unknown app": second(revoke.Handle(ctx, command.RevokeSecretKeyCommand{AppID: "nope", KeyID: created.Key.ID().String()})),
	} {
		if !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", name, err)
		}
	}
	for name, err := range map[string]error{
		"malformed key ID":   second(revoke.Handle(ctx, command.RevokeSecretKeyCommand{AppID: a.ID().String(), KeyID: "nope"})),
		"key of another app": second(revoke.Handle(ctx, command.RevokeSecretKeyCommand{AppID: other.ID().String(), KeyID: created.Key.ID().String()})),
	} {
		if !errors.Is(err, app.ErrSecretKeyNotFound) {
			t.Errorf("%s: got %v, want ErrSecretKeyNotFound", name, err)
		}
	}

	s.err = errors.New("database down")
	if _, err := create.Handle(ctx, command.CreateAppCommand{Name: "Shop"}); !errors.Is(err, s.err) {
		t.Fatal("a store failure was hidden from CreateApp")
	}
	if _, err := issue.Handle(ctx, command.CreateSecretKeyCommand{AppID: a.ID().String()}); !errors.Is(err, s.err) {
		t.Fatal("a store failure was hidden from CreateSecretKey")
	}
}

func second[T any](_ T, err error) error { return err }
