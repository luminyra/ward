package ward

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/resil"
)

func TestSharedConfigKeepsTheBurstAndTheAverage(t *testing.T) {
	for _, c := range []struct {
		in     resil.LimiterConfig
		limit  int
		window time.Duration
	}{
		{resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 10}, 10, time.Hour},
		{resil.LimiterConfig{Rate: 50, Per: time.Hour, Burst: 50}, 50, time.Hour},
		{resil.LimiterConfig{Rate: 5, Per: time.Hour, Burst: 3}, 3, 36 * time.Minute},
		{resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 6}, 6, 36 * time.Minute},
		{resil.LimiterConfig{Rate: 2}, 1, 500 * time.Millisecond},
		{resil.LimiterConfig{Rate: 1e6}, 1, time.Millisecond},
	} {
		got := sharedConfig(c.in)
		if got.Limit != c.limit || got.Window != c.window {
			t.Errorf("%+v: %d per %s, want %d per %s", c.in, got.Limit, got.Window, c.limit, c.window)
		}
	}
}

// keys records the keys a counter is asked about, and fails as told.
type keys struct {
	*resil.MemoryCounterStore
	seen []string
	err  error
}

func (k *keys) Add(ctx context.Context, key string, n int64, ttl time.Duration) (int64, error) {
	k.seen = append(k.seen, key)
	if k.err != nil {
		return 0, k.err
	}
	return k.MemoryCounterStore.Add(ctx, key, n, ttl)
}

func TestSharedCounterStoresDigestsAndCountsAcrossInstances(t *testing.T) {
	store := &keys{MemoryCounterStore: resil.NewMemoryCounterStore()}
	cfg := resil.LimiterConfig{Rate: 2, Per: time.Hour, Burst: 2}
	logger := slog.New(slog.DiscardHandler)
	first, err := newSharedCounter(store, "login/source", cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newSharedCounter(store, "login/source", cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "app/ada@example.test|203.0.113.7"
	for i, c := range []sharedCounter{first, second, first} {
		ok, err := c.Allow(ctx, key)
		if err != nil || ok != (i < 2) {
			t.Fatalf("call %d: %t, %v", i+1, ok, err)
		}
	}
	for _, k := range store.seen {
		if strings.Contains(k, "203.0.113.7") || strings.Contains(k, "ada@") {
			t.Fatalf("stored key %q", k)
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := first.Allow(cancelled, "another"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := newSharedCounter(store, "bad", resil.LimiterConfig{}, logger); err == nil {
		t.Fatal("a limit without a rate was accepted")
	}
}

// While the store fails, each instance counts on its own.
func TestSharedCounterCountsAloneWhileTheStoreFails(t *testing.T) {
	store := &keys{MemoryCounterStore: resil.NewMemoryCounterStore(), err: errors.New("down")}
	var logs strings.Builder
	c, err := newSharedCounter(store, "mail/account", resil.LimiterConfig{Rate: 1, Per: time.Hour, Burst: 1},
		slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ok, err := c.Allow(ctx, "k"); !ok || err != nil {
		t.Fatalf("first: %t, %v", ok, err)
	}
	if ok, err := c.Allow(ctx, "k"); ok || err != nil {
		t.Fatalf("second: %t, %v", ok, err)
	}
	if !strings.Contains(logs.String(), "rate limit counted by this instance alone") {
		t.Fatalf("logged %q", logs.String())
	}
}

func TestNewLimitsReportsEveryBadLimit(t *testing.T) {
	_, err := newLimits(RateLimitConfig{MaxKeys: 1}, resil.NewMemoryCounterStore(), slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("limits without rates were accepted")
	}
}
