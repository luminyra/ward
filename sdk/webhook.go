package ward

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/luminyra/hail"
	"github.com/luminyra/ward/api/event"
)

// Webhook receives what ward posts to an app's webhook URL.
//
// A function that returns an error makes ward post the message again later,
// and one user's messages wait behind it. The same message may arrive twice,
// with the same ID. A nil function drops its events.
type Webhook struct {
	// Secret is the whsec_ secret ward showed when the webhook was set.
	Secret string
	// User is told of a user created, updated or deleted, as the message's
	// Type says.
	User func(ctx context.Context, m event.Message[event.UserData]) error
	// SessionEnded is told of a session that can no longer be used: close
	// its connections and stop pushing to its device.
	SessionEnded func(ctx context.Context, m event.Message[event.SessionData]) error
	// PushTokensChanged is told of an open session whose push tokens changed:
	// drop what is cached of the user's.
	PushTokensChanged func(ctx context.Context, m event.Message[event.PushTokensData]) error
	// Logger records the messages that failed. Nil means slog.Default.
	Logger *slog.Logger
}

// Handler returns the handler of the webhook URL. It answers 401 to a request
// that ward did not sign, 500 when a function fails, and 204 otherwise,
// types it does not know included.
func (w Webhook) Handler() (http.Handler, error) {
	secret, err := hail.ParseSecret(w.Secret)
	if err != nil {
		return nil, fmt.Errorf("ward: webhook secret: %w", err)
	}
	if w.Logger == nil {
		w.Logger = slog.Default()
	}
	verifier := hail.Verifier{Secrets: []hail.Secret{secret}}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			rw.Header().Set("Allow", http.MethodPost)
			http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := verifier.VerifyRequest(r)
		if errors.Is(err, hail.ErrBodyTooLarge) {
			http.Error(rw, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(rw, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err := w.receive(r.Context(), r.Header.Get("Webhook-Id"), body); err != nil {
			w.Logger.ErrorContext(r.Context(), "ward webhook failed", slog.String("id", r.Header.Get("Webhook-Id")), slog.Any("error", err))
			http.Error(rw, "failed", http.StatusInternalServerError)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	}), nil
}

// receive gives the message of a verified body to the function of its type.
func (w Webhook) receive(ctx context.Context, id string, body []byte) error {
	var head struct {
		Type event.Type `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		return fmt.Errorf("ward: webhook body: %w", err)
	}
	switch head.Type {
	case event.UserCreated, event.UserUpdated, event.UserDeleted:
		return deliver(ctx, id, body, w.User)
	case event.SessionEnded:
		return deliver(ctx, id, body, w.SessionEnded)
	case event.SessionPushTokensChanged:
		return deliver(ctx, id, body, w.PushTokensChanged)
	}
	return nil
}

func deliver[D any](ctx context.Context, id string, body []byte, fn func(context.Context, event.Message[D]) error) error {
	if fn == nil {
		return nil
	}
	var m event.Message[D]
	if err := json.Unmarshal(body, &m); err != nil {
		return fmt.Errorf("ward: webhook body: %w", err)
	}
	m.ID = id
	return fn(ctx, m)
}
