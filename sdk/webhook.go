package ward

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/luminyra/dove/envelope"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/event"
)

// Webhook receives what ward posts to the webhooks of one or more apps.
//
// Each request is verified with Secrets, and with the AppSecrets of the app
// that its body names, before anything of the body is believed: a secret of
// one app does not pass a body that names another.
type Webhook struct {
	// Events are told of the events.
	Events
	// Secrets are the whsec_ secrets that ward showed when the webhooks were
	// created, good for any app: a webhook subscription that takes the
	// events of several apps has one. List the old and the new one while
	// a secret is rotated.
	Secrets []string
	// AppSecrets are the whsec_ secrets of each app's own webhooks, by app
	// ID. They do not pass app.deleted: ward never sends it to an app's own
	// webhooks, so whoever signed it so is not ward, and it deletes the most.
	AppSecrets map[string][]string
	// Logger records the messages that failed. Nil means slog.Default.
	Logger *slog.Logger
}

// Handler returns the handler of the webhook URL, a hail.Receiver. It answers
// 401 to a request that ward did not sign, or, with AppSecrets alone, whose
// body does not say which app it is of, 413 to one too large, 500 when a
// function fails, so that ward sends the event again, and 204 otherwise, types
// it does not know included. An event that does not decode is logged and
// answered 204, since no retry would help.
func (w Webhook) Handler() (http.Handler, error) {
	shared, err := parseSecrets(w.Secrets)
	if err != nil {
		return nil, err
	}
	perApp := make(map[string][]hail.Secret, len(w.AppSecrets))
	count := len(shared)
	for app, secrets := range w.AppSecrets {
		if perApp[app], err = parseSecrets(secrets); err != nil {
			return nil, fmt.Errorf("%w of app %q", err, app)
		}
		count += len(secrets)
	}
	if count == 0 {
		return nil, errors.New("ward: a webhook needs a secret")
	}
	return &hail.Receiver{
		Verifier: hail.Verifier{Secrets: shared},
		SecretsFor: func(body []byte) []hail.Secret {
			head, _ := envelope.HeadOf(body)
			if head.Type == event.AppDeleted {
				return nil
			}
			return perApp[head.AppID]
		},
		Handle: func(ctx context.Context, id string, body []byte) error {
			err := w.Handle(ctx, id, body)
			if errors.Is(err, event.ErrMalformed) {
				return resil.Stop(err)
			}
			return err
		},
		Logger: cmp.Or(w.Logger, slog.Default()).With(slog.String("source", "ward")),
	}, nil
}

func parseSecrets(secrets []string) ([]hail.Secret, error) {
	out := make([]hail.Secret, len(secrets))
	for i, s := range secrets {
		secret, err := hail.ParseSecret(s)
		if err != nil {
			return nil, fmt.Errorf("ward: webhook secret %d: %w", i+1, err)
		}
		out[i] = secret
	}
	return out, nil
}
