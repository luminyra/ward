package persistence

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/resil"
)

// RateLimit is a token bucket per key, kept in the database so that every
// ward instance counts against the same one. It implements rpc.Counter.
type RateLimit struct {
	db   *cask.DB
	name string
	// interval is how long one token takes to return, and window how long
	// the whole burst takes.
	interval, window time.Duration
}

// NewRateLimit returns the limit cfg describes. name keeps its keys apart
// from those of other limits. MaxWait is not used: a call is refused at once.
func NewRateLimit(db *cask.DB, name string, cfg resil.LimiterConfig) (*RateLimit, error) {
	// resil checks the values.
	if _, err := resil.NewLimiter(cfg); err != nil {
		return nil, err
	}
	per := cfg.Per
	if per == 0 {
		per = time.Second
	}
	interval := time.Duration(float64(per) / cfg.Rate)
	return &RateLimit{db: db, name: name, interval: interval, window: time.Duration(max(cfg.Burst, 1)) * interval}, nil
}

// Allow takes a token of key's bucket, or reports that there is none. It
// stores a digest of the key, which may hold an address. Call it outside a
// transaction: one that rolled back would give the token back.
func (l *RateLimit) Allow(ctx context.Context, key string) (bool, error) {
	digest := sha256.Sum256([]byte(l.name + "\x00" + key))
	// The database's clock serves every instance alike. A refused call
	// changes nothing.
	result, err := l.db.Exec(ctx, `
		INSERT INTO rate_limits AS r (key, tat)
		VALUES (@key, now() + @interval * interval '1 microsecond')
		ON CONFLICT (key) DO UPDATE SET tat = greatest(r.tat, now()) + @interval * interval '1 microsecond'
		WHERE greatest(r.tat, now()) + @interval * interval '1 microsecond' <= now() + @window * interval '1 microsecond'`,
		cask.Args{"key": digest[:], "interval": l.interval.Microseconds(), "window": l.window.Microseconds()})
	if err != nil {
		return false, err
	}
	taken, err := result.RowsAffected()
	return taken == 1, err
}

// DeleteExpiredRateLimits forgets the keys whose buckets are full again and
// returns how many there were.
func DeleteExpiredRateLimits(ctx context.Context, db *cask.DB) (int64, error) {
	result, err := db.Exec(ctx, `DELETE FROM rate_limits WHERE tat <= now()`, cask.Args{})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
