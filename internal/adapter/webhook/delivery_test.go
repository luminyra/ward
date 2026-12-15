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
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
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

// published keeps what is staged for NATS.
type published struct {
	msgs []dove.Message
	err  error
}

func (p *published) Publish(_ context.Context, msgs ...dove.Message) error {
	p.msgs = append(p.msgs, msgs...)
	return p.err
}

func message(appID uuid.UUID, kind, key string) dove.Message {
	return dove.Message{Topic: webhook.Topic, Key: key, Payload: []byte(`{"type":"` + kind + `"}`),
		Headers: map[string]string{"ward-app-id": appID.String(), "ward-event-type": kind, "traceparent": "00-trace"}}
}

func TestPublisherStagesAnEventPerWebhook(t *testing.T) {
	q, out := &queue{}, &published{}
	shop, blog := uuid.NewV7(), uuid.NewV7()
	all := newHook(t, shop, "https://shop.example.test/hooks")
	sessions := newHook(t, shop, "http://chat/hooks", "session.*")
	off := newHook(t, shop, "https://off.example.test/hooks")
	off.SetDisabled(true, now)
	webhooks := webhook.NewWebhooks(hooks{held: []*app.Webhook{all, sessions, off, newHook(t, blog, "https://blog.example.test/hooks")}}, clock.Fixed(now))
	secret := hail.NewSecret()
	webhooks.SetStatic([]webhook.Static{
		{Name: "lark", URL: "http://lark/hooks", Secrets: []hail.Secret{secret}, EventTypes: []string{"session.ended"}},
		{Name: "blog-only", URL: "http://x/hooks", Apps: []uuid.UUID{blog}},
		{Name: "off", URL: "http://x/hooks", Disabled: true},
	})
	publisher := webhook.NewPublisher(q, webhooks)
	ctx := context.Background()

	if err := publisher.Publish(ctx, message(shop, "session.ended", "user-1")); err != nil {
		t.Fatal(err)
	}
	if len(q.events) != 3 {
		t.Fatalf("staged %+v", q.events)
	}
	id := q.events[0].ID
	for i, tenant := range []string{all.ID().String(), sessions.ID().String(), "config:lark"} {
		e := q.events[i]
		if e.Tenant != tenant || e.ID != id || id == "" || e.Key != "user-1" || e.Type != "session.ended" ||
			string(e.Payload) != `{"type":"session.ended"}` || len(e.Headers) != 1 || e.Headers["traceparent"] != "00-trace" {
			t.Fatalf("event %d: %+v", i, e)
		}
	}
	q.events = nil
	m := message(shop, "user.created", "user-2")
	m.ID = "evt_2"
	if err := publisher.WithNATS(out, "acme.ward").Publish(ctx, m, message(blog, "user.deleted", "user-3")); err != nil {
		t.Fatal(err)
	}
	if len(q.events) != 3 || q.events[0].Tenant != all.ID().String() || q.events[0].ID != "evt_2" || q.events[2].Tenant != "config:blog-only" {
		t.Fatalf("staged %+v", q.events)
	}
	if len(out.msgs) != 2 {
		t.Fatalf("published %+v", out.msgs)
	}
	n := out.msgs[0]
	if n.ID != "evt_2" || n.Topic != "acme.ward.user.created" || n.Key != "user-2" || string(n.Payload) != `{"type":"user.created"}` ||
		n.Headers["Ward-Event-Type"] != "user.created" || n.Headers["Ward-App-Id"] != shop.String() || n.Headers["traceparent"] != "00-trace" ||
		n.Headers["ward-app-id"] != "" {
		t.Fatalf("published %+v", n)
	}
	if out.msgs[1].ID == "" || out.msgs[1].ID != q.events[1].ID || out.msgs[1].Topic != "acme.ward.user.deleted" {
		t.Fatalf("published %+v for %+v", out.msgs[1], q.events[1])
	}

	// An app without webhooks is still published on NATS.
	q.events, out.msgs = nil, nil
	lonely := uuid.NewV7()
	bare := dove.Message{Key: "u", Payload: []byte(`{}`), Headers: map[string]string{"ward-app-id": lonely.String(), "ward-event-type": "user.updated"}}
	if err := publisher.WithNATS(out, "").Publish(ctx, bare); err != nil || len(q.events) != 0 || len(out.msgs) != 1 ||
		out.msgs[0].Topic != "ward.events.user.updated" || len(out.msgs[0].Headers) != 2 {
		t.Fatalf("%v: staged %+v, published %+v", err, q.events, out.msgs)
	}

	if err := publisher.Publish(ctx, dove.Message{Key: "user-1"}); err == nil {
		t.Fatal("a message with no app was staged")
	}
	boom := errors.New("boom")
	if err := webhook.NewPublisher(q, webhook.NewWebhooks(hooks{err: boom}, clock.Fixed(now))).Publish(ctx, message(shop, "user.created", "u")); !errors.Is(err, boom) {
		t.Fatalf("a failing store: %v", err)
	}
	q.err = boom
	if err := publisher.Publish(ctx, message(shop, "user.created", "u")); !errors.Is(err, boom) {
		t.Fatalf("a failing queue: %v", err)
	}
	q.err, out.err = nil, boom
	if err := publisher.WithNATS(out, "").Publish(ctx, message(shop, "user.created", "u")); !errors.Is(err, boom) {
		t.Fatalf("a failing outbox: %v", err)
	}
}

func TestWebhooksResolveTheirEndpoints(t *testing.T) {
	shop := uuid.NewV7()
	hook := newHook(t, shop, "https://api.example.test/hooks", "user.*")
	old := hook.Secret()
	hook.RotateSecret(now)
	off := newHook(t, shop, "https://off.example.test/hooks")
	off.SetDisabled(true, now)
	webhooks := webhook.NewWebhooks(hooks{held: []*app.Webhook{hook, off}}, clock.Fixed(now))
	secret := hail.NewSecret()
	webhooks.SetStatic([]webhook.Static{{Name: "lark", URL: "http://lark/hooks", Secrets: []hail.Secret{secret}, EventTypes: []string{"session.*"}}, {Name: "off", URL: "http://x", Disabled: true}})
	ctx := context.Background()

	endpoint, err := webhooks.Resolve(ctx, hook.ID().String())
	current, _ := hail.ParseSecret(hook.Secret())
	previous, _ := hail.ParseSecret(old)
	if err != nil || endpoint.URL != hook.URL() || len(endpoint.Secrets) != 2 || !bytes.Equal(endpoint.Secrets[0], current) ||
		!bytes.Equal(endpoint.Secrets[1], previous) || len(endpoint.Types) != 1 || endpoint.Types[0] != "user.*" {
		t.Fatalf("%+v, %v", endpoint, err)
	}
	if endpoint, err := webhooks.Resolve(ctx, "config:lark"); err != nil || endpoint.URL != "http://lark/hooks" || len(endpoint.Secrets) != 1 || endpoint.Types[0] != "session.*" {
		t.Fatalf("config: %+v, %v", endpoint, err)
	}
	for _, tenant := range []string{uuid.NewV7().String(), off.ID().String(), "not a webhook", "config:off", "config:gone"} {
		if _, err := webhooks.Resolve(ctx, tenant); !errors.Is(err, hail.ErrNoEndpoint) {
			t.Errorf("%s: %v", tenant, err)
		}
	}
	boom := errors.New("boom")
	if _, err := webhook.NewWebhooks(hooks{err: boom}, clock.Fixed(now)).Resolve(ctx, hook.ID().String()); !errors.Is(err, boom) {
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
	hook := newHook(t, uuid.NewV7(), backend.URL+"/hooks?k=1")
	endpoint, err := webhook.NewWebhooks(hooks{held: []*app.Webhook{hook}}, clock.Fixed(now)).Resolve(context.Background(), hook.ID().String())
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
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hook.Secret(), "whsec_"))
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
	if got := logs.String(); !strings.Contains(got, "level=INFO msg=\"webhook delivered\" webhook=app-1 message_id=msg_1 attempt=2") ||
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
	held := hooks{held: []*app.Webhook{newHook(t, id, "https://a.example.test/hooks"), newHook(t, id, "https://b.example.test/hooks")}}
	boom := errors.New("boom")
	if err := webhook.NewApps(deletable{err: boom}, held, q).Delete(context.Background(), id, nil); !errors.Is(err, boom) || len(q.purged) != 0 {
		t.Fatalf("failed delete: %v, purged %v", err, q.purged)
	}
	if err := webhook.NewApps(deletable{}, hooks{err: boom}, q).Delete(context.Background(), id, nil); !errors.Is(err, boom) {
		t.Fatalf("failed listing: %v", err)
	}
	if err := webhook.NewApps(deletable{}, held, q).Delete(context.Background(), id, nil); err != nil ||
		!slices.Equal(q.purged, []string{held.held[0].ID().String(), held.held[1].ID().String()}) {
		t.Fatalf("delete: %v, purged %v", err, q.purged)
	}
	// A failed purge leaves what the webhook's absence drops later.
	q.err = boom
	if err := webhook.NewApps(deletable{}, held, q).Delete(context.Background(), id, nil); err != nil {
		t.Fatalf("delete with a failed purge: %v", err)
	}
}

// webhookStore is an app.WebhookRepository whose Delete fails as told.
type webhookStore struct {
	app.WebhookRepository
	err error
}

func (w webhookStore) Delete(context.Context, uuid.UUID, uuid.UUID) error { return w.err }

func TestRepositoryPurgesADeletedWebhook(t *testing.T) {
	q := &queue{}
	id := uuid.NewV7()
	boom := errors.New("boom")
	if err := webhook.NewRepository(webhookStore{err: boom}, q).Delete(context.Background(), uuid.NewV7(), id); !errors.Is(err, boom) || len(q.purged) != 0 {
		t.Fatalf("failed delete: %v, purged %v", err, q.purged)
	}
	if err := webhook.NewRepository(webhookStore{}, q).Delete(context.Background(), uuid.NewV7(), id); err != nil || !slices.Equal(q.purged, []string{id.String()}) {
		t.Fatalf("delete: %v, purged %v", err, q.purged)
	}
}

func TestFailedPurgeWarns(t *testing.T) {
	old := slog.Default()
	defer slog.SetDefault(old)
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	id := uuid.NewV7()
	if err := webhook.NewRepository(webhookStore{}, &queue{err: errors.New("queue unavailable")}).Delete(t.Context(), uuid.NewV7(), id); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"WARN", id.String(), "queue unavailable"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("missing %q from %q", want, logs.String())
		}
	}
}
