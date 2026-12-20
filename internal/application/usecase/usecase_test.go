package usecase_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writtest"
)

// ledger is a database that runs transactions, retrying one once when asked,
// and an outbox that stages in them.
type ledger struct {
	txs     int
	retry   bool
	staged  [][]dove.Message
	pending [][]dove.Message
	fail    error
}

func (l *ledger) Tx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(inTx{}) != nil {
		return fn(ctx)
	}
	l.txs++
	ctx = context.WithValue(ctx, inTx{}, true)
	err := fn(ctx)
	if err == nil && l.retry {
		// The transaction failed to serialize: it runs again.
		l.retry, l.pending = false, nil
		err = fn(ctx)
	}
	if err == nil {
		l.staged = append(l.staged, l.pending...)
	}
	l.pending = nil
	return err
}

type inTx struct{}

func (l *ledger) Publish(ctx context.Context, msgs ...dove.Message) error {
	if l.fail != nil {
		return l.fail
	}
	if ctx.Value(inTx{}) == nil {
		return errors.New("staged outside a transaction")
	}
	l.pending = append(l.pending, msgs)
	return nil
}

// happened is a domain event.
type happened struct{ writ.EventMeta }

func event(name string) *happened { return &happened{writ.EventMeta{Name: name, Aggregate: "a1"}} }

// mapper turns each event but "internal" into a message on its name.
func mapper(seen *[]writ.Event) usecase.Mapper {
	return func(_ context.Context, e writ.Event) ([]dove.Message, error) {
		*seen = append(*seen, e)
		switch e.EventName() {
		case "internal":
			return nil, nil
		case "broken":
			return nil, errors.New("cannot map")
		}
		return []dove.Message{{Topic: e.EventName(), Key: e.AggregateID()}}, nil
	}
}

func topics(batch []dove.Message) string {
	var names []string
	for _, m := range batch {
		names = append(names, m.Topic)
	}
	return strings.Join(names, " ")
}

func TestAUnitStagesItsEventsTogetherAtItsEnd(t *testing.T) {
	db := &ledger{}
	var seen []writ.Event
	u := usecase.NewUnit(db, db, mapper(&seen))
	ctx := t.Context()
	err := u.Tx(ctx, func(ctx context.Context) error {
		if err := u.Raise(ctx, event("user.created")); err != nil {
			return err
		}
		// A unit inside a unit joins it.
		return u.Tx(ctx, func(ctx context.Context) error {
			return u.Raise(ctx, event("internal"), event("session.ended"))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if db.txs != 1 || len(db.staged) != 1 || topics(db.staged[0]) != "user.created session.ended" {
		t.Fatalf("%d transactions staged %v", db.txs, db.staged)
	}
	writtest.AssertNames(t, seen, "user.created", "internal", "session.ended")

	// Without a unit, Raise stages at once, in the transaction of ctx.
	err = db.Tx(ctx, func(ctx context.Context) error { return u.Raise(ctx, event("machine.created")) })
	if err != nil || len(db.staged) != 2 || topics(db.staged[1]) != "machine.created" {
		t.Fatalf("raised outside a unit: %v, %v", err, db.staged)
	}
	// An event that stays inside stages nothing at all.
	if err := u.Tx(ctx, func(ctx context.Context) error { return u.Raise(ctx, event("internal")) }); err != nil || len(db.staged) != 2 {
		t.Fatalf("internal: %v, %v", err, db.staged)
	}
}

func TestAUnitThatFailsStagesNothing(t *testing.T) {
	db := &ledger{}
	var seen []writ.Event
	u := usecase.NewUnit(db, db, mapper(&seen))
	ctx := t.Context()
	boom := errors.New("boom")
	if err := u.Tx(ctx, func(ctx context.Context) error {
		_ = u.Raise(ctx, event("user.created"))
		return boom
	}); !errors.Is(err, boom) || len(db.staged) != 0 || len(seen) != 0 {
		t.Fatalf("failed unit: %v, staged %v, mapped %d", err, db.staged, len(seen))
	}
	if err := u.Tx(ctx, func(ctx context.Context) error { return u.Raise(ctx, event("broken")) }); err == nil || len(db.staged) != 0 {
		t.Fatalf("unmappable: %v, staged %v", err, db.staged)
	}
	if err := db.Tx(ctx, func(ctx context.Context) error { return u.Raise(ctx, event("broken")) }); err == nil {
		t.Fatal("an unmappable event raised outside a unit was staged")
	}
	db.fail = boom
	if err := u.Tx(ctx, func(ctx context.Context) error { return u.Raise(ctx, event("user.created")) }); !errors.Is(err, boom) {
		t.Fatalf("unstageable: %v", err)
	}
}

func TestARetriedUnitStartsWithNoEvents(t *testing.T) {
	db := &ledger{retry: true}
	var seen []writ.Event
	u := usecase.NewUnit(db, db, mapper(&seen))
	runs := 0
	err := u.Tx(t.Context(), func(ctx context.Context) error {
		runs++
		return u.Raise(ctx, event("user.updated"))
	})
	if err != nil || runs != 2 || len(db.staged) != 1 || topics(db.staged[0]) != "user.updated" {
		t.Fatalf("%v after %d runs: %v", err, runs, db.staged)
	}
}

func TestNewUnitNeedsItsParts(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	usecase.NewUnit(nil, nil, nil)
}

// rename is the input of a command that validates itself.
type rename struct{ Name string }

func (r rename) Validate() error {
	if r.Name == "" {
		return errors.New("name: required")
	}
	return nil
}

func TestChainValidatesThenCommitsInAUnit(t *testing.T) {
	db := &ledger{}
	var seen []writ.Event
	u := usecase.NewUnit(db, db, mapper(&seen))
	var order []string
	outer := writ.Middleware(func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		order = append(order, "outer")
		return next(ctx)
	})
	cmd := writ.NewCommand("test.Rename", writ.Func[rename, string](func(ctx context.Context, r rename) (string, error) {
		order = append(order, "handler")
		return r.Name, u.Raise(ctx, event("org.renamed"))
	}), usecase.Chain([]writ.Layer{outer}, u)...)
	ctx := t.Context()
	if _, err := cmd.Handle(ctx, rename{}); err == nil || db.txs != 0 {
		t.Fatalf("invalid input: %v, %d transactions", err, db.txs)
	}
	if got, err := cmd.Handle(ctx, rename{Name: "Acme"}); err != nil || got != "Acme" {
		t.Fatalf("rename: %q %v", got, err)
	}
	if db.txs != 1 || len(db.staged) != 1 || topics(db.staged[0]) != "org.renamed" || strings.Join(order, " ") != "outer outer handler" {
		t.Fatalf("%d transactions, staged %v, order %v", db.txs, db.staged, order)
	}

	// Without a transactor, a command runs in no transaction of its own.
	plain := writ.NewCommand("test.Rename", writ.Func[rename, string](func(ctx context.Context, r rename) (string, error) {
		return r.Name, nil
	}), usecase.Chain(nil, nil)...)
	if got, err := plain.Handle(ctx, rename{Name: "Acme"}); err != nil || got != "Acme" || db.txs != 1 {
		t.Fatalf("plain: %q %v, %d transactions", got, err, db.txs)
	}
}

func TestLogTellsRefusalsFromFailures(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	refused, failed := errors.New("not found"), errors.New("database down")
	status := func(err error) int {
		if errors.Is(err, refused) {
			return 404
		}
		return 500
	}
	var fail error
	cmd := writ.NewCommand("test.Do", writ.Func[struct{}, int](func(context.Context, struct{}) (int, error) {
		return 1, fail
	}), writ.Log(logger, writ.RefusedWhen(usecase.Refused(status))))
	ctx := t.Context()
	for _, c := range []struct {
		err   error
		level string
	}{{nil, "level=DEBUG"}, {refused, "level=INFO"}, {failed, "level=ERROR"}} {
		buf.Reset()
		fail = c.err
		got, err := cmd.Handle(ctx, struct{}{})
		// The caller gets the error as it was, and the handler's result
		// with it (writ v0.5.0 passes it on with the error).
		if !errors.Is(err, c.err) || err != nil && errors.Unwrap(err) != nil || got != 1 {
			t.Errorf("%v: got %d, %v", c.err, got, err)
		}
		if line := buf.String(); !strings.Contains(line, c.level) || !strings.Contains(line, "operation=test.Do") {
			t.Errorf("%v: logged %q", c.err, line)
		}
	}
}
