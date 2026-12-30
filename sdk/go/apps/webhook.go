package apps

import (
	"log/slog"
	"net/http"
	"sync/atomic"

	ward "github.com/luminyra/ward/sdk/go"
)

// Webhook is a ward.Webhook whose secrets can change while it serves. It answers
// 404 while it has none. Set the fields before the first call of Apply.
type Webhook struct {
	// Events and Logger are those of ward.Webhook.
	Events ward.Events
	Logger *slog.Logger

	handler atomic.Pointer[http.Handler]
}

// Apply switches to the secrets, those of ward.Webhook. An error leaves the ones
// from before.
func (h *Webhook) Apply(secrets []string, appSecrets map[string][]string) error {
	if len(secrets)+len(appSecrets) == 0 {
		h.handler.Store(nil)
		return nil
	}
	next, err := ward.Webhook{Events: h.Events, Secrets: secrets, AppSecrets: appSecrets, Logger: h.Logger}.Handler()
	if err != nil {
		return err
	}
	h.handler.Store(&next)
	return nil
}

func (h *Webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next := h.handler.Load()
	if next == nil {
		http.NotFound(w, r)
		return
	}
	(*next).ServeHTTP(w, r)
}
