//go:build integration

package webhook_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// backend records the bodies posted to it and answers as answer says.
type backend struct {
	mu     sync.Mutex
	got    []string
	answer func(body string) int
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	status := http.StatusOK
	if b.answer != nil {
		status = b.answer(string(body))
	}
	if status == http.StatusOK {
		b.mu.Lock()
		b.got = append(b.got, string(body))
		b.mu.Unlock()
	}
	w.WriteHeader(status)
}

func (b *backend) accepted() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.got)
}

// logs is a bytes.Buffer that the dispatcher may write while the test reads.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type fixture struct {
	t     *testing.T
	db    *cask.DB
	queue *webhook.Queue
	apps  *persistence.AppRepository
	logs  *logs
}

func setUp(t *testing.T) *fixture {
	db := dbtest.DB(t)
	return &fixture{t: t, db: db, queue: webhook.NewQueue(db), apps: persistence.NewAppRepository(db), logs: &logs{}}
}

// app stores an app whose webhooks go to b.
func (f *fixture) app(b http.Handler) uuid.UUID {
	f.t.Helper()
	server := httptest.NewServer(b)
	f.t.Cleanup(server.Close)
	a, err := app.New(uuid.NewV7(), "Shop "+uuid.NewV7().String(), time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := a.SetWebhook(server.URL); err != nil {
		f.t.Fatal(err)
	}
	if err := f.apps.Add(f.t.Context(), a); err != nil {
		f.t.Fatal(err)
	}
	return a.ID()
}

func (f *fixture) stage(appID uuid.UUID, key, body string) {
	f.t.Helper()
	err := f.queue.Publish(f.t.Context(), dove.Message{Key: key, Payload: []byte(body),
		Headers: map[string]string{"ward-app-id": appID.String()}})
	if err != nil {
		f.t.Fatal(err)
	}
}

// start runs a dispatcher of the queue, quick to look and to try again.
func (f *fixture) start(cfg webhook.DispatcherConfig) *webhook.Dispatcher {
	f.t.Helper()
	logger := slog.New(slog.NewTextHandler(f.logs, nil))
	if cfg.Interval == 0 {
		cfg.Interval = 20 * time.Millisecond
	}
	if cfg.Retry.Delay == 0 {
		cfg.Retry = resil.Retry{Delay: 50 * time.Millisecond, MaxDelay: 100 * time.Millisecond}
	}
	d := webhook.NewDispatcher(f.queue, webhook.NewSender(f.apps, clock.System{}, logger), logger, cfg)
	if err := d.Start(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		if err := d.Close(); err != nil {
			f.t.Error(err)
		}
	})
	return d
}

func (f *fixture) rows(query string) int {
	f.t.Helper()
	var n int
	if err := f.db.Pool().QueryRowContext(f.t.Context(), query).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

func TestSlowBackendDelaysNoOtherApp(t *testing.T) {
	f := setUp(t)
	release := make(chan struct{})
	slow := f.app(&backend{answer: func(string) int { <-release; return http.StatusOK }})
	defer close(release)
	quickly := &backend{}
	quick := f.app(quickly)
	for range 20 {
		f.stage(slow, uuid.NewV7().String(), "slow")
	}
	f.stage(quick, "ada", "quick")
	f.start(webhook.DispatcherConfig{})
	eventually(t, "the quick app's webhook", func() bool { return len(quickly.accepted()) == 1 })
}

// What one user's backend refuses holds back that user's later news alone,
// which follows in order once it is accepted.
func TestOrderWithinASubject(t *testing.T) {
	f := setUp(t)
	var mu sync.Mutex
	refusals := 3
	got := &backend{answer: func(body string) int {
		mu.Lock()
		defer mu.Unlock()
		if body == "ada 1" && refusals > 0 {
			refusals--
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	}}
	id := f.app(got)
	f.stage(id, "ada", "ada 1")
	f.stage(id, "ada", "ada 2")
	f.stage(id, "bob", "bob 1")
	f.start(webhook.DispatcherConfig{})
	eventually(t, "all three", func() bool { return len(got.accepted()) == 3 })
	if want := []string{"bob 1", "ada 1", "ada 2"}; !slices.Equal(got.accepted(), want) {
		t.Fatalf("got %v, want %v", got.accepted(), want)
	}
	eventually(t, "an empty queue", func() bool { return f.rows("SELECT count(*) FROM webhooks") == 0 })
}

// A backend that is down is left alone between rounds, and what was not sent
// to it keeps all its attempts.
func TestFailingBackendIsLeftAlone(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{answer: func(string) int { return http.StatusInternalServerError }})
	for range 30 {
		f.stage(id, uuid.NewV7().String(), "news")
	}
	f.start(webhook.DispatcherConfig{Retry: resil.Retry{Delay: time.Hour}})
	eventually(t, "a round", func() bool { return f.rows("SELECT count(*) FROM webhooks WHERE attempts = 1") == 8 })
	time.Sleep(200 * time.Millisecond)
	if tried := f.rows("SELECT count(*) FROM webhooks WHERE attempts > 0"); tried != 8 {
		t.Fatalf("%d were tried", tried)
	}
	if !strings.Contains(f.logs.String(), "webhook not accepted") {
		t.Fatalf("logged %s", f.logs.String())
	}
}

// A webhook that was accepted but cannot be forgotten is not sent again and
// again without pause.
func TestUnrecordedOutcomeIsNotHammered(t *testing.T) {
	f := setUp(t)
	got := &backend{}
	id := f.app(got)
	f.stage(id, "ada", "news")
	if _, err := f.db.Pool().ExecContext(t.Context(), `
		CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
		CREATE TRIGGER refuse BEFORE DELETE ON webhooks FOR EACH ROW EXECUTE FUNCTION refuse()`); err != nil {
		t.Fatal(err)
	}
	f.start(webhook.DispatcherConfig{Retry: resil.Retry{Delay: time.Hour}})
	eventually(t, "the attempt", func() bool { return len(got.accepted()) == 1 })
	time.Sleep(200 * time.Millisecond)
	if n := len(got.accepted()); n != 1 {
		t.Fatalf("sent %d times", n)
	}
	if !strings.Contains(f.logs.String(), "cannot send webhooks") {
		t.Fatalf("logged %s", f.logs.String())
	}
}

// Webhooks that are refused again and again take turns with newer ones.
func TestRefusedWebhooksStarveNoOthers(t *testing.T) {
	f := setUp(t)
	got := &backend{answer: func(body string) int {
		if body == "bad" {
			return http.StatusUnprocessableEntity
		}
		return http.StatusOK
	}}
	id := f.app(got)
	for range 40 {
		f.stage(id, uuid.NewV7().String(), "bad")
	}
	f.stage(id, "ada", "good")
	f.start(webhook.DispatcherConfig{Retry: resil.Retry{Delay: time.Millisecond, MaxDelay: time.Millisecond}})
	eventually(t, "the good one", func() bool { return len(got.accepted()) == 1 })
}

// While all that is left waits its turn behind a webhook to be tried again,
// the app is not taken up.
func TestBlockedWebhooksAreLeft(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{answer: func(string) int { return http.StatusInternalServerError }})
	f.stage(id, "ada", "1")
	f.stage(id, "ada", "2")
	f.start(webhook.DispatcherConfig{Retry: resil.Retry{Delay: time.Hour}})
	// The round failed, so the app is left for as long as a retry waits.
	eventually(t, "the rest", func() bool {
		return f.rows("SELECT count(*) FROM webhook_leases WHERE expires_at > now() + interval '30 minutes'") == 1
	})
	version := func() int { return f.rows("SELECT xmin::text::bigint FROM webhook_leases") }
	// Past the rest after the failed round, which this test made an hour.
	if _, err := f.db.Pool().ExecContext(t.Context(), "UPDATE webhook_leases SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	before := version()
	time.Sleep(200 * time.Millisecond)
	if after := version(); after != before {
		t.Fatal("the lease was taken with nothing to send")
	}
}

// lost fails to read any app, and records how long it was given.
type lost struct {
	app.Repository
	given chan time.Duration
}

func (l lost) Get(ctx context.Context, _ uuid.UUID) (*app.App, error) {
	deadline, _ := ctx.Deadline()
	select {
	case l.given <- time.Until(deadline):
	default:
	}
	return nil, errors.New("database lost")
}

// A webhook that could not be tried keeps its attempts and is not dropped,
// however old, and trying has a deadline within the lease.
func TestWebhookNotSentIsNoAttempt(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{})
	f.stage(id, "ada", "news")
	apps := lost{given: make(chan time.Duration, 1)}
	logger := slog.New(slog.NewTextHandler(f.logs, nil))
	d := webhook.NewDispatcher(f.queue, webhook.NewSender(apps, clock.System{}, logger), logger,
		webhook.DispatcherConfig{Interval: 20 * time.Millisecond, Lifetime: time.Nanosecond, Retry: resil.Retry{Delay: time.Hour}})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if given := <-apps.given; given <= 0 || given > 25*time.Second {
		t.Fatalf("given %v", given)
	}
	eventually(t, "the failure", func() bool { return strings.Contains(f.logs.String(), "database lost") })
	if f.rows("SELECT count(*) FROM webhooks WHERE attempts = 0") != 1 {
		t.Fatal("the webhook was counted or dropped")
	}
}

func TestOldFailingWebhookIsDropped(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{answer: func(string) int { return http.StatusGone }})
	f.stage(id, "ada", "ada@example.test")
	f.start(webhook.DispatcherConfig{Lifetime: 300 * time.Millisecond})
	eventually(t, "the drop", func() bool { return f.rows("SELECT count(*) FROM webhooks") == 0 })
	out := f.logs.String()
	if strings.Count(out, "webhook not delivered and dropped") != 1 || strings.Contains(out, "ada@") {
		t.Fatalf("logged %s", out)
	}
}

// Stopping neither waits for a slow backend nor counts the attempt it cuts
// short.
func TestShutdownAbandonsAttempts(t *testing.T) {
	f := setUp(t)
	asked, release := make(chan struct{}, 1), make(chan struct{})
	id := f.app(&backend{answer: func(string) int {
		asked <- struct{}{}
		<-release
		return http.StatusOK
	}})
	defer close(release)
	f.stage(id, "ada", "news")
	d := f.start(webhook.DispatcherConfig{})
	<-asked
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Wait(); err != nil {
		t.Fatal(err)
	}
	if f.rows("SELECT count(*) FROM webhooks WHERE attempts = 0") != 1 || f.rows("SELECT count(*) FROM webhook_leases WHERE expires_at > now()") != 0 {
		t.Fatal("the cut attempt was counted, or the app stayed taken")
	}
}

func TestQueueStagesOnlyForAWebhookAndACommit(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{})
	none, err := app.New(uuid.NewV7(), "Quiet", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.apps.Add(t.Context(), none); err != nil {
		t.Fatal(err)
	}
	f.stage(none.ID(), "ada", "news")
	failed := f.db.Tx(t.Context(), func(ctx context.Context) error {
		if err := f.queue.Publish(ctx, dove.Message{Key: "ada", Headers: map[string]string{"ward-app-id": id.String()}, Payload: []byte("x")}); err != nil {
			return err
		}
		return context.Canceled
	})
	if failed == nil || f.rows("SELECT count(*) FROM webhooks") != 0 {
		t.Fatalf("staged %d: %v", f.rows("SELECT count(*) FROM webhooks"), failed)
	}
	if err := f.queue.Publish(t.Context(), dove.Message{Key: "ada"}); err == nil {
		t.Fatal("a message with no app was staged")
	}
}

// What stands behind a webhook that waits for its retry waits with it, so
// that a backend long down leaves nothing due to be looked through.
func TestBlockedSubjectHasNothingDue(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{answer: func(string) int { return http.StatusServiceUnavailable }})
	f.stage(id, "ada", "ada 1")
	f.stage(id, "ada", "ada 2")
	f.start(webhook.DispatcherConfig{Retry: resil.Retry{Delay: time.Hour}})
	eventually(t, "the refusal", func() bool { return f.rows("SELECT count(*) FROM webhooks WHERE attempts = 1") == 1 })
	f.stage(id, "ada", "ada 3")
	if due := f.rows("SELECT count(*) FROM webhooks WHERE due_at <= now()"); due != 0 {
		t.Fatalf("%d are due", due)
	}
	if n := f.rows("SELECT count(*) FROM webhooks WHERE attempts = 0"); n != 2 {
		t.Fatalf("%d untried", n)
	}
}

// A backlog is not kept for longer than a day past its lifetime, tried or
// not.
func TestSweepDropsStaleWebhooks(t *testing.T) {
	f := setUp(t)
	id := f.app(&backend{})
	f.stage(id, "ada", "old")
	f.stage(id, "bob", "older than its lifetime")
	f.stage(id, "cat", "new")
	for subject, age := range map[string]string{"ada": "97 hours", "bob": "73 hours"} {
		if _, err := f.db.Exec(t.Context(), "UPDATE webhooks SET created_at = now() - @age::interval WHERE subject = @subject",
			cask.Args{"age": age, "subject": subject}); err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(f.logs, nil))
	d := webhook.NewDispatcher(f.queue, webhook.NewSender(f.apps, clock.System{}, logger), logger, webhook.DispatcherConfig{})
	if err := d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.rows("SELECT count(*) FROM webhooks") != 2 || f.rows("SELECT count(*) FROM webhooks WHERE subject = 'ada'") != 0 {
		t.Fatal("the wrong ones were dropped")
	}
	if !strings.Contains(f.logs.String(), "count=1") {
		t.Fatalf("logged %s", f.logs.String())
	}
}
