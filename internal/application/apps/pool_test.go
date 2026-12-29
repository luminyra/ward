package apps_test

import (
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

func TestSharingUsersAndSignUp(t *testing.T) {
	ctx := t.Context()
	s := &store{apps: map[uuid.UUID]*app.App{}}
	manager := &apps.Manager{Apps: s, Cache: &cache{}, Clock: clock.Fixed(now)}
	shop, err := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil || shop.PoolID() != shop.ID() || !slices.Equal(shop.SignUp(), []user.Kind{user.EmailKind}) {
		t.Fatalf("create: %v", err)
	}
	blog, err := manager.Create(ctx, apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String(), CloseSignUp: true})
	if err != nil || blog.PoolID() != shop.PoolID() || len(blog.SignUp()) != 0 || !shop.SignsUp(user.EmailKind) {
		t.Fatalf("create sharing: %v", err)
	}
	for _, unknown := range []string{"nope", uuid.NewV7().String()} {
		_, err := manager.Create(ctx, apps.NewApp{Name: "Lost", ShareUsersWith: unknown})
		if invalid, ok := errors.AsType[*veto.Error](err); !ok || invalid.Violations[0].Field != "share_users_with" {
			t.Fatalf("share with %q: %v", unknown, err)
		}
	}
	if len(s.apps) != 2 {
		t.Fatalf("%d apps were created", len(s.apps))
	}

	got, err := manager.SetSignUp(ctx, blog.ID(), []user.Kind{user.UsernameKind}, "")
	if err != nil || got.SignsUp(user.EmailKind) || !got.SignsUp(user.UsernameKind) {
		t.Fatalf("set sign up: %v", err)
	}
	if got, err = manager.SetSignUp(ctx, blog.ID(), nil, ""); err != nil || got.SignsUp(user.EmailKind) || got.SignsUp(user.UsernameKind) {
		t.Fatalf("close sign up: %v", err)
	}
	if _, err := manager.SetSignUp(ctx, uuid.NewV7(), []user.Kind{user.EmailKind}, ""); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
}
