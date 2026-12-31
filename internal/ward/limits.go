package ward

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/port/rpc"
)

// limits are the rate limiters: of each client address, and of the devices
// waiting for their approval at one, which each instance counts on its own, and, counted in one store for all of them, of each
// account for sign-in, mail, codes and second factors, of text messages, and
// of each machine's token requests.
type limits struct {
	client             rpc.Limiter
	services           rpc.Limiter
	waiting            rpc.Limiter
	devices            rpc.DeviceLoginLimit
	login, mail, codes rpc.AccountLimit
	factors            rpc.FactorLimit
	texts              rpc.TextLimit
	machines           rpc.MachineLimit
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
		},
		mail: rpc.AccountLimit{
			PerSource:  shared("mail/source", cfg.Mail.PerSource),
			PerAccount: shared("mail/account", cfg.Mail.PerAccount),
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
		machines: rpc.MachineLimit{PerMachine: shared("machines/tokens", cfg.MachineTokens)},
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
}

// newSharedCounter counts in store as cfg says, read as sharedConfig does.
// While the store cannot be reached, each instance counts on its own, and
// logs why.
func newSharedCounter(store resil.CounterStore, name string, cfg resil.LimiterConfig, logger *slog.Logger, metrics *otelresil.Metrics) (sharedCounter, error) {
	if err := cfg.Validate(); err != nil {
		return sharedCounter{}, err
	}
	shared := sharedConfig(cfg)
	shared.OnStoreError = func(err error) {
		logger.Warn("rate limit counted by this instance alone", slog.String("limit", name), slog.String("error", err.Error()))
	}
	l, err := resil.NewSharedLimiter(store, name, metrics.SharedLimiterConfig(name, shared))
	return sharedCounter{name: name, limiter: l, metrics: metrics}, err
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

// Allow takes a call from key's limit, or reports that none is left. The
// store holds a digest of key, which holds addresses.
func (c sharedCounter) Allow(ctx context.Context, key string) (bool, error) {
	digest := sha256.Sum256([]byte(key))
	err := c.metrics.Count(ctx, c.name, c.limiter.Do(ctx, hex.EncodeToString(digest[:]), func(context.Context) error { return nil }))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, resil.ErrLimited):
		return false, nil
	default:
		return false, err
	}
}
