package query_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/app/query"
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

func TestQueries(t *testing.T) {
	a, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	rm := readModel{t: t, app: a}
	ctx := t.Context()
	appID := a.ID().String()

	if got, err := query.NewGetAppHandler(rm).Handle(ctx, query.GetAppQuery{AppID: appID}); err != nil || got != a {
		t.Fatal("a valid app ID was not looked up")
	}
	if _, err := query.NewGetAppHandler(rm).Handle(ctx, query.GetAppQuery{AppID: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("a malformed app ID was not refused")
	}
	if all, err := query.NewListAppsHandler(rm).Handle(ctx, query.ListAppsQuery{}); err != nil || len(all) != 1 {
		t.Fatal("ListApps lost the read model's result")
	}

	keys := query.NewListSecretKeysHandler(rm)
	if _, err := keys.Handle(ctx, query.ListSecretKeysQuery{AppID: appID}); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Handle(ctx, query.ListSecretKeysQuery{AppID: uuid.NewV7().String()}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("the keys of an unknown app were listed")
	}

	auth := query.NewAuthenticateSecretKeyHandler(rm)
	if got, err := auth.Handle(ctx, query.AuthenticateSecretKeyQuery{Secret: app.GenerateSecretKey()}); err != nil || got != a {
		t.Fatal("a valid key was not looked up")
	}
	if _, err := auth.Handle(ctx, query.AuthenticateSecretKeyQuery{Secret: "sk_nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatal("a malformed key was not refused")
	}

	check := query.NewCheckOriginHandler(rm)
	for _, tc := range []struct {
		appID, origin string
		want          bool
	}{
		{"", "https://shop.example.com", true},
		{appID, "https://shop.example.com", true},
		{uuid.NewV7().String(), "https://shop.example.com", false},
		{"nope", "https://shop.example.com", false},
		{"", "https://Shop.example.com", false},
		{"", "null", false},
	} {
		if got, err := check.Handle(ctx, query.CheckOriginQuery{AppID: tc.appID, Origin: tc.origin}); err != nil || got != tc.want {
			t.Errorf("CheckOrigin(%q, %q) = %v, %v", tc.appID, tc.origin, got, err)
		}
	}
}
