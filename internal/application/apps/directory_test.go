package apps_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
)

// readModel fails the test if a handler looks up a value it should have
// refused on sight.
type readModel struct {
	t   *testing.T
	app *app.App
}

func (m readModel) AppByID(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != m.app.ID() {
		return nil, app.ErrNotFound
	}
	return m.app, nil
}

func (m readModel) AppBySecretKey(context.Context, app.Digest) (*app.App, error) { return m.app, nil }

func (m readModel) AllApps(context.Context) ([]*app.App, error) { return []*app.App{m.app}, nil }

func (m readModel) SecretKeysOfApp(_ context.Context, appID uuid.UUID) ([]*app.SecretKey, error) {
	if appID != m.app.ID() {
		m.t.Fatal("listed the keys of the wrong app")
	}
	return []*app.SecretKey{}, nil
}

func (m readModel) OriginAllowed(_ context.Context, id uuid.UUID, origin app.Origin) (bool, error) {
	if origin != "https://shop.example.com" {
		m.t.Fatalf("looked up origin %q", origin)
	}
	return id == uuid.UUID{} || id == m.app.ID(), nil
}

func TestReads(t *testing.T) {
	a, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	rm := readModel{t: t, app: a}
	ctx := t.Context()
	appID := a.ID()
	manager := &apps.Manager{Reads: rm}
	directory := apps.Directory{Reads: rm}

	if got, err := manager.Get(ctx, appID); err != nil || got != a {
		t.Fatal("Get lost the read model's result")
	}
	if got, err := directory.App(ctx, appID); err != nil || got != a {
		t.Fatal("a valid app ID was not looked up")
	}
	if all, err := manager.List(ctx); err != nil || len(all) != 1 {
		t.Fatal("List lost the read model's result")
	}

	if _, err := manager.ListSecretKeys(ctx, appID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ListSecretKeys(ctx, uuid.NewV7()); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("the keys of an unknown app were listed")
	}

	if got, err := directory.BySecretKey(ctx, app.GenerateSecretKey()); err != nil || got != a {
		t.Fatal("a valid key was not looked up")
	}
	if _, err := directory.BySecretKey(ctx, "sk_nope"); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("a malformed key was not refused")
	}

	for _, tc := range []struct {
		appID  uuid.UUID
		origin string
		want   bool
	}{
		{uuid.UUID{}, "https://shop.example.com", true},
		{appID, "https://shop.example.com", true},
		{uuid.NewV7(), "https://shop.example.com", false},
		{uuid.UUID{}, "https://Shop.example.com", false},
		{uuid.UUID{}, "null", false},
	} {
		if got, err := directory.OriginAllowed(ctx, tc.appID, tc.origin); err != nil || got != tc.want {
			t.Errorf("OriginAllowed(%v, %q) = %v, %v", tc.appID, tc.origin, got, err)
		}
	}
}
