package webhook_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
)

// queue keeps what is enqueued.
type queue struct {
	events []hail.Event
	purged []string
	err    error
}

func (q *queue) Enqueue(_ context.Context, tx *sql.Tx, events ...hail.Event) error {
	if tx != nil {
		return errors.New("staged in a transaction of its own")
	}
	q.events = append(q.events, events...)
	return q.err
}

func (q *queue) Purge(_ context.Context, tenant string) (int64, error) {
	q.purged = append(q.purged, tenant)
	return 1, q.err
}

func TestPublisherStagesAnEventPerMessage(t *testing.T) {
	q := &queue{}
	appID := uuid.NewV7()
	err := webhook.NewPublisher(q).Publish(context.Background(), dove.Message{
		ID: "msg_1", Topic: webhook.Topic, Key: "user-1", Payload: []byte(`{}`),
		Headers: map[string]string{"ward-app-id": appID.String(), "ward-event-type": "user.created", "traceparent": "00-trace"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(q.events) != 1 {
		t.Fatalf("staged %+v", q.events)
	}
	e := q.events[0]
	if e.ID != "msg_1" || e.Tenant != appID.String() || e.Key != "user-1" || e.Type != "user.created" ||
		string(e.Payload) != `{}` || len(e.Headers) != 1 || e.Headers["traceparent"] != "00-trace" {
		t.Fatalf("staged %+v", e)
	}
	if err := webhook.NewPublisher(q).Publish(context.Background(), dove.Message{Key: "user-1"}); err == nil || len(q.events) != 1 {
		t.Fatalf("a message with no app: %v, %d staged", err, len(q.events))
	}
}

func TestResolverFindsTheAppsWebhook(t *testing.T) {
	a, hook := newApp(t, "https://api.example.test/hooks")
	ctx := context.Background()
	endpoint, err := webhook.Resolver(apps{held: a}).Resolve(ctx, a.ID().String())
	key, _ := hook.Key()
	if err != nil || endpoint.URL != hook.URL || len(endpoint.Secrets) != 1 || !bytes.Equal(endpoint.Secrets[0], key) {
		t.Fatalf("%+v, %v", endpoint, err)
	}
	none, _ := newApp(t, "")
	for name, resolver := range map[string]hail.Resolver{
		"unknown app": webhook.Resolver(apps{held: a}),
		"no webhook":  webhook.Resolver(apps{held: none}),
	} {
		tenant := uuid.NewV7().String()
		if name == "no webhook" {
			tenant = none.ID().String()
		}
		if _, err := resolver.Resolve(ctx, tenant); !errors.Is(err, hail.ErrNoEndpoint) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := webhook.Resolver(apps{held: a}).Resolve(ctx, "not an app"); !errors.Is(err, hail.ErrNoEndpoint) {
		t.Errorf("not an app: %v", err)
	}
	boom := errors.New("boom")
	if _, err := webhook.Resolver(apps{held: a, err: boom}).Resolve(ctx, a.ID().String()); !errors.Is(err, boom) {
		t.Errorf("failing lookup: %v", err)
	}
}

// The sender reaches a backend on loopback, which hail's default client
// refuses, signs as Standard Webhooks describes, and follows no redirect.
func TestSenderSignsAsStandardWebhooks(t *testing.T) {
	var got *http.Request
	var sent []byte
	followed := false
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		got = r
		sent, _ = io.ReadAll(r.Body)
		if r.URL.Query().Has("moved") {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer backend.Close()
	a, hook := newApp(t, backend.URL+"/hooks?k=1")
	endpoint, err := webhook.Resolver(apps{held: a}).Resolve(context.Background(), a.ID().String())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"type":"user.created"}`)
	sender := webhook.NewSender()
	sender.Now = func() time.Time { return now }
	if err := sender.Send(context.Background(), hail.Delivery{Event: hail.Event{ID: "msg_1", Payload: payload}, Endpoint: endpoint, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	at := strconv.FormatInt(now.Unix(), 10)
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hook.Secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("msg_1." + at + "." + string(payload)))
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if got.Method != http.MethodPost || got.URL.String() != "/hooks?k=1" || string(sent) != string(payload) ||
		got.Header.Get("Webhook-Id") != "msg_1" || got.Header.Get("Webhook-Timestamp") != at ||
		got.Header.Get("Webhook-Signature") != want || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("User-Agent") != "ward" {
		t.Fatalf("%s %s %q %v, want signature %s", got.Method, got.URL, sent, got.Header, want)
	}

	endpoint.URL = backend.URL + "/hooks?moved=1&token=receiver-secret"
	err = sender.Send(context.Background(), hail.Delivery{Event: hail.Event{ID: "msg_2", Payload: payload}, Endpoint: endpoint, Attempt: 1})
	if status, ok := errors.AsType[*hail.StatusError](err); !ok || status.Code != http.StatusTemporaryRedirect || followed ||
		strings.Contains(err.Error(), "receiver-secret") {
		t.Fatalf("a redirect: %v, followed %t", err, followed)
	}
}

func TestDeliveredLogsWhatWasAccepted(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	boom := errors.New("boom")
	var answer error
	h := webhook.Delivered(logger)(func(context.Context, hail.Delivery) error { return answer })
	d := hail.Delivery{Event: hail.Event{ID: "msg_1", Tenant: "app-1", Payload: []byte(`{"email":"ada@example.test"}`)}, Attempt: 2}
	answer = boom
	if err := h(context.Background(), d); !errors.Is(err, boom) || logs.Len() != 0 {
		t.Fatalf("refused: %v, logged %q", err, logs.String())
	}
	answer = nil
	if err := h(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := logs.String(); !strings.Contains(got, "level=INFO msg=\"webhook delivered\" app.id=app-1 message_id=msg_1 attempt=2") ||
		strings.Contains(got, "ada@") {
		t.Fatalf("logged %q", got)
	}
}

func TestTracedRunsTheDoveMiddleware(t *testing.T) {
	var seen dove.Message
	traced := webhook.Traced(func(next dove.Handler) dove.Handler {
		return func(ctx context.Context, m dove.Message) error {
			seen = m
			return next(ctx, m)
		}
	})
	called := false
	h := traced(func(context.Context, hail.Delivery) error { called = true; return nil })
	d := hail.Delivery{Event: hail.Event{ID: "msg_1", Key: "user-1", Headers: map[string]string{"traceparent": "00-trace"}, Payload: []byte(`{}`)}}
	if err := h(context.Background(), d); err != nil || !called {
		t.Fatalf("%v, called %t", err, called)
	}
	if seen.ID != "msg_1" || seen.Topic != webhook.Topic || seen.Key != "user-1" || seen.Headers["traceparent"] != "00-trace" {
		t.Fatalf("saw %+v", seen)
	}
}

// deletable is an app repository whose Delete fails as told.
type deletable struct {
	app.Repository
	err error
}

func (d deletable) Delete(context.Context, uuid.UUID, func(*app.App) error) error { return d.err }

func TestAppsPurgeTheWebhooksOfADeletedApp(t *testing.T) {
	q := &queue{}
	id := uuid.NewV7()
	boom := errors.New("boom")
	if err := webhook.NewApps(deletable{err: boom}, q).Delete(context.Background(), id, nil); !errors.Is(err, boom) || len(q.purged) != 0 {
		t.Fatalf("failed delete: %v, purged %v", err, q.purged)
	}
	if err := webhook.NewApps(deletable{}, q).Delete(context.Background(), id, nil); err != nil || len(q.purged) != 1 || q.purged[0] != id.String() {
		t.Fatalf("delete: %v, purged %v", err, q.purged)
	}
	// A failed purge leaves what its app's lack of a webhook drops later.
	q.err = boom
	if err := webhook.NewApps(deletable{}, q).Delete(context.Background(), id, nil); err != nil {
		t.Fatalf("delete with a failed purge: %v", err)
	}
}
