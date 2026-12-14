package webhook

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/resil"
)

const (
	// inFlight is how many webhooks of one app are sent at a time.
	inFlight = 8
	// leaseFor outlasts one attempt and what is recorded after it.
	leaseFor = 3 * timeout
	// recordTimeout bounds the recording of an outcome, which happens even
	// when the dispatcher is stopping, so that an accepted webhook is not
	// sent again.
	recordTimeout = 5 * time.Second
	// roundTimeout bounds a round, from taking the lease to the end of its
	// last attempt, so that nothing is sent or recorded once another ward may
	// have taken the app over.
	roundTimeout = leaseFor - recordTimeout - 5*time.Second
	// staleGrace is how long past its lifetime a webhook may still wait for
	// the attempt that gives it up, before Sweep drops it without one.
	staleGrace = 24 * time.Hour
)

// DispatcherConfig says when webhooks are tried. The zero value is what
// README.md describes.
type DispatcherConfig struct {
	// Interval is the time between looks for work. Zero means a second.
	Interval time.Duration
	// Retry is the wait before a failed webhook is tried again. Zero means 5
	// seconds, then twice as long each time, up to an hour.
	Retry resil.Retry
	// Lifetime is how old a webhook that still fails is given up. Zero means
	// three days.
	Lifetime time.Duration
}

// Dispatcher sends the webhooks of a Queue. Those of different apps go side
// by side, so that a slow or failing backend delays no one else's, and those
// of one app's users too, each user's in order. Any number of dispatchers may
// share a queue: one at a time sends an app's.
type Dispatcher struct {
	queue  *Queue
	sender dove.Publisher
	cfg    DispatcherConfig
	logger *slog.Logger

	cancel  context.CancelFunc
	running sync.WaitGroup
	stopped chan struct{}
	started atomic.Bool
}

// NewDispatcher sends what queue holds with sender.
func NewDispatcher(queue *Queue, sender dove.Publisher, logger *slog.Logger, cfg DispatcherConfig) *Dispatcher {
	cfg.Interval = cmp.Or(cfg.Interval, time.Second)
	cfg.Lifetime = cmp.Or(cfg.Lifetime, 72*time.Hour)
	cfg.Retry.Delay = cmp.Or(cfg.Retry.Delay, 5*time.Second)
	cfg.Retry.MaxDelay = cmp.Or(cfg.Retry.MaxDelay, time.Hour)
	cfg.Retry.Multiplier = cmp.Or(cfg.Retry.Multiplier, 2)
	return &Dispatcher{queue: queue, sender: sender, cfg: cfg, logger: logger, stopped: make(chan struct{})}
}

// Start sends in the background until Shutdown or Close.
func (d *Dispatcher) Start(ctx context.Context) error {
	ctx, d.cancel = context.WithCancel(context.WithoutCancel(ctx))
	d.started.Store(true)
	d.running.Go(func() {
		tick := time.NewTicker(d.cfg.Interval)
		defer tick.Stop()
		for {
			if err := d.dispatch(ctx); err != nil && ctx.Err() == nil {
				d.logger.ErrorContext(ctx, "cannot look for webhooks", slog.String("error", err.Error()))
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
	go func() {
		d.running.Wait()
		close(d.stopped)
	}()
	return nil
}

// Wait blocks until the dispatcher has stopped.
func (d *Dispatcher) Wait() error {
	<-d.stopped
	return nil
}

// Shutdown abandons the attempts under way, which are made again later, and
// waits, within ctx, for what was accepted to be recorded. An app's backend
// being slow does not delay it.
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	if !d.started.Load() {
		return nil
	}
	d.cancel()
	select {
	case <-d.stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close is Shutdown with all the time it takes.
func (d *Dispatcher) Close() error { return d.Shutdown(context.Background()) }

// Sweep drops the webhooks that are a day past their lifetime, which only a
// backlog too long to work through leaves behind, so that it does not grow
// without limit.
func (d *Dispatcher) Sweep(ctx context.Context) error {
	n, err := d.queue.expire(ctx, d.cfg.Lifetime+staleGrace)
	if n > 0 {
		d.logger.ErrorContext(ctx, "webhooks not delivered and dropped", slog.Int64("count", n))
	}
	return err
}

// dispatch sets to work on every app that has webhooks due and no one
// sending them.
func (d *Dispatcher) dispatch(ctx context.Context) error {
	apps, err := d.queue.waiting(ctx)
	if err != nil {
		return err
	}
	for _, appID := range apps {
		owner := uuid.NewV7()
		claimed, err := d.queue.claim(ctx, appID, owner, leaseFor)
		if err != nil {
			return err
		}
		if claimed {
			d.running.Go(func() { d.drain(ctx, appID, owner) })
		}
	}
	return nil
}

// drain sends an app's webhooks, a round at a time, until none is due.
func (d *Dispatcher) drain(ctx context.Context, appID, owner uuid.UUID) {
	var rest time.Duration
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
		defer cancel()
		if _, err := d.queue.hold(ctx, appID, owner, rest); err != nil {
			d.failed(ctx, appID, err)
		}
	}()
	for more := true; more && ctx.Err() == nil; {
		var err error
		more, rest, err = d.round(ctx, appID, owner)
		d.failed(ctx, appID, err)
	}
	// A round cut short by stopping says nothing of the backend.
	if ctx.Err() != nil {
		rest = 0
	}
}

// round sends the webhooks due now, one of each user. It reports whether to
// go on, and if not, how long to leave the app alone: as long as a first
// retry waits when all of the round failed, or the queue did.
func (d *Dispatcher) round(ctx context.Context, appID, owner uuid.UUID) (more bool, rest time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, roundTimeout)
	defer cancel()
	held, err := d.queue.hold(ctx, appID, owner, leaseFor)
	if err != nil || !held {
		return false, 0, err
	}
	due, err := d.queue.due(ctx, appID, inFlight, d.cfg.Lifetime)
	if err != nil || len(due) == 0 {
		return false, 0, err
	}
	var accepted atomic.Int32
	errs := make([]error, len(due))
	var sends sync.WaitGroup
	for i, w := range due {
		sends.Go(func() {
			ok, err := d.send(ctx, appID, w)
			if ok {
				accepted.Add(1)
			}
			errs[i] = err
		})
	}
	sends.Wait()
	// A webhook whose outcome is not recorded stays due, and would be sent
	// again at once if the rounds went on.
	if err := errors.Join(errs...); err != nil || accepted.Load() == 0 {
		return false, d.cfg.Retry.Delay, err
	}
	return true, 0, nil
}

// failed logs a failure of the queue, unless there is none or the dispatcher
// is stopping.
func (d *Dispatcher) failed(ctx context.Context, appID uuid.UUID, err error) {
	if err != nil && ctx.Err() == nil {
		d.logger.ErrorContext(ctx, "cannot send webhooks", slog.String("app.id", appID.String()), slog.String("error", err.Error()))
	}
}

// send makes one attempt at w and records what came of it. It reports whether
// the webhook was accepted, and what kept it from being tried or its outcome
// from being recorded.
func (d *Dispatcher) send(ctx context.Context, appID uuid.UUID, w queued) (accepted bool, broken error) {
	m, err := w.message()
	if err == nil {
		err = d.sender.Publish(ctx, m)
	}
	switch {
	// Stopping, or the end of the round, cut the attempt short, which
	// therefore does not count.
	case err != nil && ctx.Err() != nil:
		return false, nil
	case errors.Is(err, errNotSent):
		return false, err
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	attrs := []any{slog.String("app.id", appID.String()), slog.String("message_id", w.ID), slog.Int("attempt", w.Attempts+1)}
	switch {
	case err == nil:
		return true, d.queue.remove(record, w.Seq)
	case w.Expired:
		// The log says which, and nothing of its content: a webhook holds a
		// user's address.
		d.logger.ErrorContext(ctx, "webhook not delivered and dropped", append(attrs, slog.String("error", err.Error()))...)
		return false, d.queue.remove(record, w.Seq)
	default:
		d.logger.WarnContext(ctx, "webhook not accepted", append(attrs, slog.String("error", err.Error()))...)
		return false, d.queue.postpone(record, w, d.cfg.Retry.Backoff(w.Attempts+1))
	}
}
