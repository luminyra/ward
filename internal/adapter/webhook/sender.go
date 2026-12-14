package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// timeout is how long an app's backend has to accept a webhook.
const timeout = 10 * time.Second

// errNotSent reports a webhook that could not be tried, which is therefore no
// attempt at it.
var errNotSent = errors.New("webhook: not sent")

// Sender posts webhooks, as the publisher of a Dispatcher.
type Sender struct {
	apps    app.Repository
	clock   clock.Clock
	client  *http.Client
	logger  *slog.Logger
	deliver dove.Handler
}

// NewSender looks up in apps where each webhook goes. Each delivery runs
// through middleware, the first outermost.
func NewSender(apps app.Repository, clk clock.Clock, logger *slog.Logger, middleware ...dove.Middleware) *Sender {
	// Connections to a backend are kept for the next round, rather than
	// opened anew for most of it.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = inFlight
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// A redirect is not an acceptance, and following one would carry the
		// signed user data to wherever it points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s := &Sender{apps: apps, clock: clk, client: client, logger: logger}
	s.deliver = s.send
	for _, m := range slices.Backward(middleware) {
		s.deliver = m(s.deliver)
	}
	return s
}

// Publish posts each message to its app's webhook, and succeeds for one
// whose app is gone or has none. A failure is worth another attempt.
func (s *Sender) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, m := range msgs {
		if err := s.deliver(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

func (s *Sender) send(ctx context.Context, m dove.Message) error {
	appID, err := uuid.Parse(m.Headers[appHeader])
	if err != nil {
		return dove.Permanent(fmt.Errorf("webhook: no app: %w", err))
	}
	a, err := s.apps.Get(ctx, appID)
	if errors.Is(err, app.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errNotSent, err)
	}
	hook := a.Webhook()
	if hook.URL == "" {
		return nil
	}
	if err := s.post(ctx, hook, m); err != nil {
		return fmt.Errorf("webhook of app %s: %w", appID, err)
	}
	s.logger.InfoContext(ctx, "webhook delivered", slog.String("app.id", appID.String()), slog.String("message_id", m.ID))
	return nil
}

// post makes one attempt at delivering m, signed as of now, so that a
// receiver can refuse a recorded request replayed later.
func (s *Sender) post(ctx context.Context, hook app.Webhook, m dove.Message) error {
	key, err := hook.Key()
	if err != nil {
		return fmt.Errorf("unusable secret: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(m.Payload))
	if err != nil {
		return errors.New("unusable URL")
	}
	at := strconv.FormatInt(s.clock.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ward")
	req.Header.Set("Webhook-Id", m.ID)
	req.Header.Set("Webhook-Timestamp", at)
	req.Header.Set("Webhook-Signature", sign(key, m.ID, at, m.Payload))
	resp, err := s.client.Do(req)
	if err != nil {
		// The URL may carry a credential of the receiver's in its query, and
		// stays out of the error, which is logged and stored.
		if failed, ok := errors.AsType[*url.Error](err); ok {
			err = failed.Err
		}
		return err
	}
	// A short answer is read so that the connection is used again.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("answered %d", resp.StatusCode)
	}
	return nil
}

// sign returns the v1 signature of Standard Webhooks.
func sign(key []byte, id, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
