// Package ratelimit limits how often each key, such as a client address or
// an account, may act. Limits live in memory, so each ward instance
// enforces its own.
package ratelimit

import (
	"sync"
	"time"

	"github.com/luminyra/memo"
	"github.com/luminyra/resil"
)

// Policy allows Burst actions at once and Rate actions per Per after that.
type Policy struct {
	Rate  float64
	Per   time.Duration
	Burst int
}

// Keyed holds a token bucket per key.
type Keyed struct {
	cfg resil.LimiterConfig
	// idle is how long a bucket takes to refill completely. A bucket idle
	// that long is full, the same as a new one, so it can be forgotten.
	idle    time.Duration
	mu      sync.Mutex
	buckets *memo.Cache[string, *resil.Limiter]
}

// New tracks up to capacity keys. When more keys are active, the least
// recently used buckets are forgotten and start full again.
func New(p Policy, capacity int) (*Keyed, error) {
	cfg := resil.LimiterConfig{Rate: p.Rate, Per: p.Per, Burst: p.Burst}
	if _, err := resil.NewLimiter(cfg); err != nil {
		return nil, err
	}
	buckets, err := memo.New(memo.Config[string, *resil.Limiter]{Capacity: capacity})
	if err != nil {
		return nil, err
	}
	per := p.Per
	if per <= 0 {
		per = time.Second
	}
	idle := time.Duration(float64(max(p.Burst, 1)) / p.Rate * float64(per))
	return &Keyed{cfg: cfg, idle: idle, buckets: buckets}, nil
}

// Allow takes a token from key's bucket and reports whether there was one.
func (k *Keyed) Allow(key string) bool {
	k.mu.Lock()
	l, ok := k.buckets.Peek(key)
	if !ok {
		l, _ = resil.NewLimiter(k.cfg) // New checked the configuration.
	}
	k.buckets.SetWithTTL(key, l, k.idle)
	k.mu.Unlock()
	return l.Allow()
}
