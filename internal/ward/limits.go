package ward

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/rpc"
)

// limits are the rate limiters: of each client address, and of the devices
// waiting for their approval at one, which each instance counts on its own, and, counted in one store for all of them, of each
// account for sign-in, mail, codes and second factors, of text messages, of
// each machine's token requests and of the clients that an address registers.
type limits struct {
	client             rpc.Limiter
	services           rpc.Limiter
	waiting            rpc.Limiter
	devices            rpc.DeviceLoginLimit
	login, mail, codes rpc.AccountLimit
	factors            rpc.FactorLimit
	texts              rpc.TextLimit
	machines           rpc.MachineLimit
	registrations      rpc.RegistrationLimit
}

// newLimits builds the rate limiters the configuration describes, with the
// per-account ones counted in store.
func newLimits(cfg RateLimitConfig, store resil.CounterStore, logger *slog.Logger, metrics *otelresil.Metrics) (limits, error) {
	var errs []error
	shared := func(name string, c resil.LimiterConfig) rpc.Counter {
		l, err := newSharedCounter(store, name, c, logger, metrics)
		errs = append(errs, err)
		return l
	}
	client, err := resil.NewKeyedLimiter(cfg.ClientIP, cfg.MaxKeys)
	errs = append(errs, err)
	services, err := resil.NewKeyedLimiter(cfg.ServiceLookups, cfg.MaxKeys)
	errs = append(errs, err)
	waiting, err := resil.NewKeyedLimiter(cfg.DeviceLogins.Polls, cfg.MaxKeys)
	errs = append(errs, err)
	built := limits{
		client: client, services: services, waiting: waiting,
		devices: rpc.DeviceLoginLimit{PerAddress: shared("devices/address", cfg.DeviceLogins.PerAddress)},
		login: rpc.AccountLimit{
			PerSource:  shared("login/source", cfg.Login.PerSource),
			PerAccount: shared("login/account", cfg.Login.PerAccount),
			Rates:      func(r app.AccountRates) app.RatePair { return r.Login },
		},
		mail: rpc.AccountLimit{
			PerSource:  shared("mail/source", cfg.Mail.PerSource),
			PerAccount: shared("mail/account", cfg.Mail.PerAccount),
			Rates:      func(r app.AccountRates) app.RatePair { return r.Mail },
		},
		codes: rpc.AccountLimit{
			PerSource:  shared("codes/source", cfg.Codes.PerSource),
			PerAccount: shared("codes/account", cfg.Codes.PerAccount),
			PerAddress: shared("codes/address", cfg.Codes.PerAddress),
		},
		factors: rpc.FactorLimit{
			PerSource:  shared("factors/source", cfg.Factors.PerSource),
			PerAccount: shared("factors/account", cfg.Factors.PerAccount),
			PerAddress: shared("factors/address", cfg.Factors.PerAddress),
		},
		texts: rpc.TextLimit{
			PerSource: shared("texts/source", cfg.Texts.PerSource),
			PerApp:    shared("texts/app", cfg.Texts.PerApp),
		},
		machines:      rpc.MachineLimit{PerMachine: shared("machines/tokens", cfg.MachineTokens)},
		registrations: rpc.RegistrationLimit{PerAddress: shared("clients/address", cfg.ClientRegistrations)},
	}
	if err := errors.Join(errs...); err != nil {
		return limits{}, err
	}
	return built, nil
}

// sharedCounter is an rpc.Counter that every instance counts against. Its
// decisions are counted in resil.calls under its name.
type sharedCounter struct {
	name    string
	limiter *resil.SharedLimiter
	metrics *otelresil.Metrics
	// rated are the limiters of the rates that apps set, which count in the
	// same store.
	rated *ratedLimiters
}

// maxRated bounds the limiters kept, one for each rate in use.
const maxRated = 256

// ratedLimiters makes a limiter for each rate, once. What they counted is in
// the store, so forgetting one loses nothing.
type ratedLimiters struct {
	build func(resil.SharedLimiterConfig) (*resil.SharedLimiter, error)
	mu    sync.Mutex
	made  map[app.Rate]*resil.SharedLimiter
}

func (r *ratedLimiters) of(rate app.Rate) (*resil.SharedLimiter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok := r.made[rate]; ok {
		return l, nil
	}
	l, err := r.build(resil.SharedLimiterConfig{Limit: rate.Max, Window: rate.Window})
	if err != nil {
		return nil, err
	}
	if len(r.made) >= maxRated {
		clear(r.made)
	}
	r.made[rate] = l
	return l, nil
}

// defaultsOf is what the configuration says where apps set nothing, the limits
// as the counters read them.
func defaultsOf(cfg Config) app.Defaults {
	rate := func(c resil.LimiterConfig) app.Rate {
		shared := sharedConfig(c)
		return app.Rate{Max: shared.Limit, Window: shared.Window}
	}
	limits := cfg.RateLimits
	return app.Defaults{
		Sessions:  session.Times{Idle: cfg.Tokens.RefreshTTL, Lifetime: cfg.Tokens.SessionTTL},
		AccessTTL: cfg.Tokens.AccessTTL,
		Accounts: app.AccountRates{
			Login: app.RatePair{PerSource: rate(limits.Login.PerSource), PerAccount: rate(limits.Login.PerAccount)},
			Mail:  app.RatePair{PerSource: rate(limits.Mail.PerSource), PerAccount: rate(limits.Mail.PerAccount)},
		},
		Texts:    rate(limits.Texts.PerApp),
		Breaches: cfg.Passwords.BreachCheckURL != "",
	}
}

// newSharedCounter counts in store as cfg says, read as sharedConfig does.
// While the store cannot be reached, each instance counts on its own, and
// logs why.
func newSharedCounter(store resil.CounterStore, name string, cfg resil.LimiterConfig, logger *slog.Logger, metrics *otelresil.Metrics) (sharedCounter, error) {
	if err := cfg.Validate(); err != nil {
		return sharedCounter{}, err
	}
	build := func(shared resil.SharedLimiterConfig) (*resil.SharedLimiter, error) {
		shared.OnStoreError = func(err error) {
			logger.Warn("rate limit counted by this instance alone", slog.String("limit", name), slog.String("error", err.Error()))
		}
		return resil.NewSharedLimiter(store, name, metrics.SharedLimiterConfig(name, shared))
	}
	l, err := build(sharedConfig(cfg))
	rated := &ratedLimiters{build: build, made: map[app.Rate]*resil.SharedLimiter{}}
	return sharedCounter{name: name, limiter: l, metrics: metrics, rated: rated}, err
}

// sharedConfig reads a "rate/period burst=n" limit as a SharedLimiter's: its
// burst in the time the burst takes to come back. Both allow the same calls
// at once and on average, 10/1h burst=10 being 10 calls an hour, and
// 5/1h burst=3 being 3 calls in 36 minutes; but the shared limit counts in
// windows, giving the whole of a spent burst back a window later rather
// than a call at a time.
func sharedConfig(cfg resil.LimiterConfig) resil.SharedLimiterConfig {
	limit := max(cfg.Burst, 1)
	per := cmp.Or(cfg.Per, time.Second)
	window := time.Duration(float64(per) * float64(limit) / cfg.Rate)
	return resil.SharedLimiterConfig{Limit: limit, Window: max(window, time.Millisecond)}
}

// Allow takes a call from key's limit, which is the rate or, for the zero one,
// the configuration's, or reports that none is left. The store holds a digest
// of key, which holds addresses. A rate with the same window as the one before
// it goes on counting where that left off.
func (c sharedCounter) Allow(ctx context.Context, key string, rate app.Rate) (bool, error) {
	limiter := c.limiter
	if rate != (app.Rate{}) {
		var err error
		if limiter, err = c.rated.of(rate); err != nil {
			return false, err
		}
	}
	digest := sha256.Sum256([]byte(key))
	err := c.metrics.Count(ctx, c.name, limiter.Do(ctx, hex.EncodeToString(digest[:]), func(context.Context) error { return nil }))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, resil.ErrLimited):
		return false, nil
	default:
		return false, err
	}
}
