package ward

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/memo"
	memonats "github.com/luminyra/memo/nats"
	memoredis "github.com/luminyra/memo/redis"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/redis/go-redis/v9"
)

func registerAuthBus(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*redis.Client, error) {
		opts, err := redis.ParseURL(c.Need[Config]().Redis.URL)
		if err != nil {
			return nil, err
		}
		return redis.NewClient(opts), nil
	})
}

func authCaches(c *ioc.Container) (appcache.Config, error) {
	cfg := c.Need[Config]()
	a := cfg.AuthCache
	logger := c.Need[*slog.Logger]()
	out := appcache.Config{TTL: a.TTL, SecretKeyTTL: a.SecretKeyTTL, Capacity: a.Capacity,
		OnError: func(op string, _ []string, err error) {
			logger.Warn("auth cache invalidation failed", "operation", op, "error", err)
		}}
	for name, dst := range map[string]*memo.Broadcaster{"apps": &out.Apps, "keys": &out.Keys, "origins": &out.Origins} {
		var err error
		switch {
		case cfg.NATS.URL != "":
			*dst, err = memonats.NewBroadcaster(c.Need[natsLink]().conn, memonats.BroadcasterConfig{Name: "ward." + name})
		case cfg.Redis.URL != "":
			*dst, err = memoredis.NewBroadcaster(c.Need[*redis.Client](), memoredis.BroadcasterConfig{Name: cfg.Redis.Prefix + "ward." + name})
		default:
			continue
		}
		if err != nil {
			return out, err
		}
		*dst = retryBus{*dst, logger}
	}
	return out, nil
}

// A broker outage at boot must not prevent local authentication. Once
// subscribed, the adapter handles subsequent reconnects itself.
type retryBus struct {
	memo.Broadcaster
	logger *slog.Logger
}

func (b retryBus) Subscribe(fn func([]string), reset func()) (func() error, error) {
	stop, err := b.Broadcaster.Subscribe(fn, reset)
	if err == nil {
		return stop, nil
	}
	b.logger.Warn("auth cache subscription deferred", "error", err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				done <- nil
				return
			case <-time.After(time.Second):
				stop, err := b.Broadcaster.Subscribe(fn, reset)
				if err == nil {
					reset()
					<-ctx.Done()
					done <- stop()
					return
				}
			}
		}
	}()
	return func() error { cancel(); return <-done }, nil
}
