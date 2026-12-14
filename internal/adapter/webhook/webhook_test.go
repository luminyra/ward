package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// store is one user, and the transaction and outbox around it.
type store struct {
	user.Repository
	held   *user.User
	staged []dove.Message
	fail   error
}

func (s *store) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *store) Publish(_ context.Context, msgs ...dove.Message) error {
	s.staged = append(s.staged, msgs...)
	return nil
}

func (s *store) Add(_ context.Context, u *user.User) error {
	s.held = u
	return s.fail
}

func (s *store) Lock(context.Context, uuid.UUID) (*user.User, error) {
	if s.held == nil {
		return nil, user.ErrNotFound
	}
	return s.held, nil
}

func (s *store) Update(_ context.Context, _ uuid.UUID, fn func(*user.User) error) error {
	c := *s.held
	if err := fn(&c); err != nil {
		return err
	}
	s.held = &c
	return s.fail
}

func (s *store) Delete(context.Context, uuid.UUID) error { return s.fail }

type body struct {
	Type      string
	Timestamp time.Time
	Data      struct {
		AppID uuid.UUID
		User  struct {
			UserID        uuid.UUID
			Email         string
			EmailVerified bool
			DisplayName   string
			Disabled      bool
		}
	}
}

func decode(t *testing.T, m dove.Message) body {
	t.Helper()
	var b body
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUsersStagesWhatAnAppCanSee(t *testing.T) {
	s := &store{}
	users := webhook.NewUsers(s, s, s, clock.Fixed(now))
	ctx := context.Background()
	email, err := user.ParseEmail("ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Register(uuid.NewV7(), uuid.NewV7(), email, "Ada", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	change := func(fn func(*user.User) error) {
		t.Helper()
		if err := users.Update(ctx, u.ID(), fn); err != nil {
			t.Fatal(err)
		}
	}
	if err := users.Add(ctx, u); err != nil {
		t.Fatal(err)
	}
	change(func(u *user.User) error { return u.ChangePassword("another hash") })
	change(func(u *user.User) error { u.VerifyEmail(now); return nil })
	change(func(u *user.User) error { u.VerifyEmail(now); return nil })
	change(func(u *user.User) error { u.Disable(); return nil })
	if err := users.Delete(ctx, u.ID()); err != nil {
		t.Fatal(err)
	}

	var kinds []string
	for _, m := range s.staged {
		b := decode(t, m)
		kinds = append(kinds, b.Type)
		if m.Topic != webhook.Topic || m.Key != u.ID().String() || m.Headers["ward-app-id"] != u.AppID().String() ||
			!b.Timestamp.Equal(now) || b.Data.AppID != u.AppID() || b.Data.User.UserID != u.ID() ||
			b.Data.User.Email != "ada@example.test" || b.Data.User.DisplayName != "Ada" {
			t.Fatalf("%s: %+v %+v", b.Type, m, b)
		}
	}
	if got := strings.Join(kinds, " "); got != "user.created user.updated user.updated user.deleted" {
		t.Fatalf("staged %s", got)
	}
	verified, disabled := decode(t, s.staged[1]).Data.User, decode(t, s.staged[2]).Data.User
	if !verified.EmailVerified || verified.Disabled || !disabled.Disabled {
		t.Fatalf("verified %+v, disabled %+v", verified, disabled)
	}
}

func TestUsersStagesNothingForAFailedChange(t *testing.T) {
	boom := errors.New("boom")
	email := user.RestoreEmail("ada@example.test")
	u := user.Restore(uuid.NewV7(), uuid.NewV7(), email, "", "hash", user.Active, nil, now)
	s := &store{fail: boom}
	users := webhook.NewUsers(s, s, s, clock.Fixed(now))
	ctx := context.Background()
	for name, err := range map[string]error{
		"add":    users.Add(ctx, u),
		"update": users.Update(ctx, u.ID(), func(u *user.User) error { u.Disable(); return nil }),
		"fn":     users.Update(ctx, u.ID(), func(*user.User) error { return boom }),
		"delete": users.Delete(ctx, u.ID()),
	} {
		if !errors.Is(err, boom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.held = nil
	if err := users.Delete(ctx, u.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("delete of an unknown user: %v", err)
	}
	if len(s.staged) != 0 {
		t.Fatalf("staged %+v", s.staged)
	}
}

// apps holds one app.
type apps struct {
	app.Repository
	held *app.App
	err  error
}

func (a apps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if a.err != nil {
		return nil, a.err
	}
	if id != a.held.ID() {
		return nil, app.ErrNotFound
	}
	return a.held, nil
}

func newApp(t *testing.T, url string) (*app.App, app.Webhook) {
	t.Helper()
	a, err := app.New(uuid.NewV7(), "Shop", now)
	if err != nil {
		t.Fatal(err)
	}
	hook, err := a.SetWebhook(url)
	if err != nil {
		t.Fatal(err)
	}
	return a, hook
}

func message(appID uuid.UUID) dove.Message {
	return dove.Message{ID: "msg_1", Topic: webhook.Topic, Payload: []byte(`{"type":"user.created"}`),
		Headers: map[string]string{"ward-app-id": appID.String()}}
}

func TestSenderSignsAsStandardWebhooks(t *testing.T) {
	var got *http.Request
	var sent []byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, sent = r, nil
		sent, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer backend.Close()
	a, hook := newApp(t, backend.URL+"/hooks?k=1")
	sender := webhook.NewSender(apps{held: a}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	m := message(a.ID())
	if err := sender.Publish(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	at := strconv.FormatInt(now.Unix(), 10)
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hook.Secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("msg_1." + at + "." + string(m.Payload)))
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if got.Method != http.MethodPost || got.URL.String() != "/hooks?k=1" || string(sent) != string(m.Payload) ||
		got.Header.Get("Webhook-Id") != "msg_1" || got.Header.Get("Webhook-Timestamp") != at ||
		got.Header.Get("Webhook-Signature") != want || got.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s %q %v, want signature %s", got.Method, got.URL, sent, got.Header, want)
	}
}

func TestSenderFailures(t *testing.T) {
	calls, followed := 0, false
	var answer int
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		calls++
		if answer == http.StatusTemporaryRedirect {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(answer)
	}))
	defer backend.Close()
	a, _ := newApp(t, backend.URL+"/hooks?token=receiver-secret")
	sender := webhook.NewSender(apps{held: a}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusInternalServerError, http.StatusNotFound} {
		answer = status
		err := sender.Publish(context.Background(), message(a.ID()))
		if err == nil || !strings.Contains(err.Error(), strconv.Itoa(status)) || strings.Contains(err.Error(), "receiver-secret") {
			t.Fatalf("answer %d: %v", status, err)
		}
	}
	if followed {
		t.Fatal("a redirect was followed")
	}
	answer = http.StatusOK
	if err := sender.Publish(context.Background(), message(a.ID())); err != nil || calls != 4 {
		t.Fatalf("after %d calls: %v", calls, err)
	}
}

// A round of sends to one backend reuses the connections of the last.
func TestSenderKeepsConnections(t *testing.T) {
	var opened atomic.Int32
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
	}))
	backend.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	backend.Start()
	defer backend.Close()
	a, _ := newApp(t, backend.URL)
	sender := webhook.NewSender(apps{held: a}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	for range 10 {
		var round sync.WaitGroup
		for range 8 {
			round.Go(func() {
				if err := sender.Publish(context.Background(), message(a.ID())); err != nil {
					t.Error(err)
				}
			})
		}
		round.Wait()
	}
	if n := opened.Load(); n > 16 {
		t.Fatalf("opened %d connections for 10 rounds of 8", n)
	}
}

func TestSenderKeepsURLOutOfErrors(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	url := backend.URL + "/hooks?token=receiver-secret"
	backend.Close()
	a, _ := newApp(t, url)
	sender := webhook.NewSender(apps{held: a}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	if err := sender.Publish(context.Background(), message(a.ID())); err == nil || strings.Contains(err.Error(), "receiver-secret") {
		t.Fatalf("got %v", err)
	}
}

func TestSenderDropsWhatHasNowhereToGo(t *testing.T) {
	a, _ := newApp(t, "")
	sender := webhook.NewSender(apps{held: a}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	for _, appID := range []uuid.UUID{a.ID(), uuid.NewV7()} {
		if err := sender.Publish(context.Background(), message(appID)); err != nil {
			t.Fatal(err)
		}
	}
	boom := errors.New("boom")
	failing := webhook.NewSender(apps{held: a, err: boom}, clock.Fixed(now), slog.New(slog.DiscardHandler))
	if err := failing.Publish(context.Background(), message(a.ID())); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if err := sender.Publish(context.Background(), dove.Message{}); err == nil {
		t.Fatal("a message with no app was accepted")
	}
}
