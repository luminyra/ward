//go:build integration

package persistence_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
)

func TestRateLimit(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	hourly := resil.LimiterConfig{Rate: 6, Per: time.Hour, Burst: 6}
	// Two instances of one limit count together.
	first, err := persistence.NewRateLimit(db, "login", hourly)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := persistence.NewRateLimit(db, "login", hourly)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for i := range 20 {
		limit := first
		if i%2 == 1 {
			limit = second
		}
		wg.Go(func() {
			ok, err := limit.Allow(ctx, "ada")
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 6 {
		t.Fatalf("%d calls were allowed, want the burst of 6", allowed)
	}

	allow := func(l *persistence.RateLimit, key string) bool {
		t.Helper()
		ok, err := l.Allow(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	other, _ := persistence.NewRateLimit(db, "mail", hourly)
	if !allow(first, "bob") || !allow(other, "ada") {
		t.Fatal("keys or limits share a bucket")
	}

	// A token returns once its interval has passed. Burst zero means one.
	quick, _ := persistence.NewRateLimit(db, "quick", resil.LimiterConfig{Rate: 1, Per: 200 * time.Millisecond})
	if !allow(quick, "k") || allow(quick, "k") {
		t.Fatal("want one token at a time")
	}
	time.Sleep(250 * time.Millisecond)
	if !allow(quick, "k") {
		t.Fatal("the token did not return")
	}

	time.Sleep(250 * time.Millisecond)
	if n, err := persistence.DeleteExpiredRateLimits(ctx, db); err != nil || n != 1 {
		t.Fatalf("forgot %d keys: %v", n, err)
	}
	if allow(first, "ada") {
		t.Fatal("cleaning up returned a spent budget")
	}

	if _, err := persistence.NewRateLimit(db, "bad", resil.LimiterConfig{}); err == nil {
		t.Fatal("a limit of nothing was accepted")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := first.Allow(gone, "ada"); err == nil {
		t.Fatal("a database failure was hidden")
	}
	if _, err := persistence.DeleteExpiredRateLimits(gone, db); err == nil {
		t.Fatal("a database failure was hidden")
	}
}
