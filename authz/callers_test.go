package authz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luminyra/seal/workload"
)

func TestHandlerCallers(t *testing.T) {
	coffer, err := NewClientWith("http://coffer", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(nil, func(context.Context, string) (Actor, error) { return Actor{}, ErrUnavailable }, coffer, "coffer", "atoll")
	for caller, want := range map[string]int{"": 401, "lark": 403, "atoll": 503} {
		r := httptest.NewRequest("GET", Prefix+"identity", nil)
		r.Header.Set("Authorization", "Bearer token")
		if caller != "" {
			r = r.WithContext(workload.WithCaller(r.Context(), workload.Caller{Service: caller}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Error(caller, w.Code)
		}
	}
	for _, origin := range []string{"", "ftp://x", "https://x/path", "https://u@x"} {
		if _, err := NewClientWith(origin, http.DefaultClient); err == nil {
			t.Error("accepted", origin)
		}
	}
	if _, err := NewClientWith("https://x", nil); err == nil {
		t.Error("accepted a nil client")
	}
}
