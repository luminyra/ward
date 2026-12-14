// Package webhook tells apps' backends of changes to their users. A change
// is staged in an outbox in the transaction that makes it, and a relay posts
// it, signed as https://www.standardwebhooks.com describes.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Topic is the outbox topic of webhooks.
const Topic = "ward.webhook"

// appHeader names the app a staged message is for.
const appHeader = "ward-app-id"

// timeout is how long an app's backend has to accept a webhook.
const timeout = 10 * time.Second

// The types of event.
const (
	userCreated = "user.created"
	userUpdated = "user.updated"
	userDeleted = "user.deleted"
)

// event is the body of a webhook. Data holds the user as they are after the
// change, or were before being deleted, so a receiver need only store or
// drop what it is given.
type event struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      data      `json:"data"`
}

type data struct {
	AppID uuid.UUID `json:"appId"`
	User  subject   `json:"user"`
}

// subject is what an app can see of a user. A change that leaves it as it
// was, such as of the password, is no news.
type subject struct {
	UserID        uuid.UUID `json:"userId"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"emailVerified"`
	DisplayName   string    `json:"displayName"`
	Disabled      bool      `json:"disabled"`
}

func subjectOf(u *user.User) subject {
	return subject{
		UserID: u.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
		DisplayName: u.DisplayName(), Disabled: !u.CanSignIn(),
	}
}

// Users is a user.Repository that stages a webhook for every change made
// through it, in the transaction of the change. Whether the app has a
// webhook is looked up when it is sent. The news of one user arrives in the
// order it happened. Users removed with their app are not told of.
type Users struct {
	user.Repository
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
}

// NewUsers watches repo. tx runs the transactions repo joins, and publisher
// must stage in the transaction of the publishing context.
func NewUsers(repo user.Repository, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Users {
	return &Users{Repository: repo, tx: tx, publisher: publisher, clock: clk}
}

func (r *Users) Add(ctx context.Context, u *user.User) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, u); err != nil {
			return err
		}
		return r.stage(ctx, userCreated, u.AppID(), subjectOf(u))
	})
}

func (r *Users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		var appID uuid.UUID
		var before, after subject
		err := r.Repository.Update(ctx, id, func(u *user.User) error {
			appID, before = u.AppID(), subjectOf(u)
			if err := fn(u); err != nil {
				return err
			}
			after = subjectOf(u)
			return nil
		})
		if err != nil || before == after {
			return err
		}
		return r.stage(ctx, userUpdated, appID, after)
	})
}

func (r *Users) Delete(ctx context.Context, id uuid.UUID) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		u, err := r.Lock(ctx, id)
		if err != nil {
			return err
		}
		if err := r.Repository.Delete(ctx, id); err != nil {
			return err
		}
		return r.stage(ctx, userDeleted, u.AppID(), subjectOf(u))
	})
}

func (r *Users) stage(ctx context.Context, kind string, appID uuid.UUID, who subject) error {
	body, err := json.Marshal(event{Type: kind, Timestamp: r.clock.Now().UTC(), Data: data{AppID: appID, User: who}})
	if err != nil {
		return err
	}
	return r.publisher.Publish(ctx, dove.Message{
		Topic: Topic, Key: who.UserID.String(), Payload: body,
		Headers: map[string]string{appHeader: appID.String()},
	})
}

// Sender posts staged webhooks, as the publisher of their outbox's relay.
type Sender struct {
	apps    app.Repository
	clock   clock.Clock
	client  *http.Client
	logger  *slog.Logger
	deliver dove.Handler

	// breakers holds one circuit breaker per URL: a backend that is down
	// fails at once for a while, rather than make every other app's
	// webhooks wait out its timeouts.
	mu       sync.Mutex
	breakers map[string]*resil.Breaker
}

// NewSender looks up in apps where each webhook goes. Each delivery runs
// through middleware, the first outermost.
func NewSender(apps app.Repository, clk clock.Clock, logger *slog.Logger, middleware ...dove.Middleware) *Sender {
	client := &http.Client{
		Timeout: timeout,
		// A redirect is not an acceptance, and following one would carry the
		// signed user data to wherever it points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s := &Sender{apps: apps, clock: clk, client: client, logger: logger, breakers: map[string]*resil.Breaker{}}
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
		return err
	}
	hook := a.Webhook()
	if hook.URL == "" {
		return nil
	}
	breaker, err := s.breaker(hook.URL)
	if err != nil {
		return err
	}
	err = breaker.Do(ctx, func(ctx context.Context) error { return s.post(ctx, hook, m) })
	if err != nil {
		return fmt.Errorf("webhook of app %s: %w", appID, err)
	}
	s.logger.InfoContext(ctx, "webhook delivered", slog.String("app.id", appID.String()), slog.String("message_id", m.ID))
	return nil
}

func (s *Sender) breaker(url string) (*resil.Breaker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.breakers[url]; ok {
		return b, nil
	}
	b, err := resil.NewBreaker(resil.BreakerConfig{Failures: 3})
	if err != nil {
		return nil, err
	}
	s.breakers[url] = b
	return b, nil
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

// DeadLetters returns the dead-letter publisher of the webhooks' relay,
// which logs what it gives up on and keeps nothing: a webhook holds a user's
// address.
func DeadLetters(logger *slog.Logger) dove.Publisher { return deadLetters{logger} }

type deadLetters struct{ logger *slog.Logger }

func (d deadLetters) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, m := range msgs {
		d.logger.ErrorContext(ctx, "webhook not delivered and dropped",
			slog.String("app.id", m.Headers[appHeader]), slog.String("message_id", m.ID),
			slog.String("attempt", m.Headers["dove-attempt"]), slog.String("error", m.Headers["dove-error"]))
	}
	return nil
}
