//go:build integration

package persistence_test

import (
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestAnAppKeepsItsPolicies(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo := persistence.NewAppRepository(db)
	shop := newApp(t, db)
	before, err := repo.Get(ctx, shop.ID())
	if err != nil || before.SessionTimes().Set() || before.AccountRates() != (app.AccountRates{}) || before.TextRate() != (app.Rate{}) {
		t.Fatalf("a new app has policies of its own: %v", err)
	}
	times := session.Times{Idle: 24 * time.Hour, Lifetime: 72 * time.Hour}
	codes := challenge.Policy{Lifetime: 5 * time.Minute, MaxAttempts: 3}
	texts := app.Rate{Max: 100, Window: time.Hour}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error {
		if err := a.SetSessionTimes(times); err != nil {
			return err
		}
		if err := a.SetCodePolicy(codes); err != nil {
			return err
		}
		if err := a.SetDeviceLoginLifetime(5 * time.Minute); err != nil {
			return err
		}
		return a.SetTextRate(texts)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, shop.ID())
	if err != nil || got.SessionTimes() != times || got.CodePolicy() != codes || got.DeviceLoginLifetime() != 5*time.Minute || got.TextRate() != texts {
		t.Fatalf("got %+v, %v", got, err)
	}
}
