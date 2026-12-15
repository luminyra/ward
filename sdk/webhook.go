package ward

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/luminyra/hail"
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
	// ID.
	AppSecrets map[string][]string
	// Logger records the messages that failed. Nil means slog.Default.
	Logger *slog.Logger
}

// maxBody is the largest body accepted.
const maxBody = 1 << 20

// Handler returns the handler of the webhook URL. It answers 401 to a request
// that ward did not sign, 413 to one too large, 500 when a function fails,
// and 204 otherwise, types it does not know included.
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
	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			rw.Header().Set("Allow", http.MethodPost)
			http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxBody))
		if err != nil {
			status := http.StatusBadRequest
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(rw, http.StatusText(status), status)
			return
		}
		// The app a body names picks the secrets that check it; it is
		// believed only once one of them does.
		var head struct {
			Data struct {
				AppID string `json:"appId"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &head)
		secrets := append(append([]hail.Secret(nil), shared...), perApp[head.Data.AppID]...)
		if len(secrets) == 0 || hail.Verify(r.Header, body, secrets...) != nil {
			http.Error(rw, "unauthorized", http.StatusUnauthorized)
			return
		}
		id := r.Header.Get(hail.HeaderID)
		if err := w.Handle(r.Context(), id, body); err != nil {
			logger.ErrorContext(r.Context(), "ward webhook failed", slog.String("id", id), slog.Any("error", err))
			http.Error(rw, "failed", http.StatusInternalServerError)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	}), nil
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
