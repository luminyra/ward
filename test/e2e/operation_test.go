//go:build integration

package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// get returns the status and body of url.
func get(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// The internal listener serves the probes and the metrics, and the public
// one serves no metrics.
func TestInternalListener(t *testing.T) {
	t.Parallel()
	h := start(t)
	if r := h.c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`); r.status != http.StatusOK {
		t.Fatalf("create an app: %d", r.status)
	}
	base := "http://" + h.svc.InternalAddr().String()
	for _, path := range []string{"/livez", "/readyz"} {
		if status, body := get(t, base+path); status != http.StatusOK {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	status, body := get(t, base+"/metrics")
	if status != http.StatusOK || !strings.Contains(body, "rpc_server") || !strings.Contains(body, "db_client") {
		t.Errorf("/metrics: %d\n%s", status, body)
	}
	if status, _ := get(t, h.c.base+"/metrics"); status != http.StatusNotFound {
		t.Errorf("the public listener answered /metrics with %d", status)
	}
}

// Without the access log, a request that ward answers, or refuses, leaves
// no record of itself.
func TestAccessLog(t *testing.T) {
	t.Parallel()
	for name, on := range map[string]bool{"on": true, "off": false} {
		t.Run(name, func(t *testing.T) {
			var settings []string
			if !on {
				settings = []string{"access_log = false\n"}
			}
			h := start(t, settings...)
			if r := h.c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`); r.status != http.StatusOK {
				t.Fatalf("create an app: %d", r.status)
			}
			unknown := map[string]string{rpc.AppHeader: "019b5c3e-0000-7000-8000-000000000000"}
			if r := h.c.do("POST", "/v1/sessions:login", unknown, `{}`); r.status < 400 || r.status >= 500 {
				t.Fatalf("an unknown app: %d", r.status)
			}
			logged := h.logRecords(t, func(r map[string]any) bool { return r["msg"] == "http request" || r["msg"] == "rpc call" })
			if on != (len(logged) > 0) {
				t.Errorf("request records: %v", logged)
			}
		})
	}
}
