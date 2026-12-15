package breach

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const known = "correct horse battery"

// restOf is what follows the prefix in the hash of known.
const rest = "C62ECE399A22ED30D490EF333BE7FDE7385"

func TestRangeAPI(t *testing.T) {
	var asked, answer string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		if r.Header.Get("Add-Padding") != "true" || r.Header.Get("User-Agent") != "ward" {
			t.Error("headers missing")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer server.Close()
	logs := &bytes.Buffer{}
	api := NewRangeAPI(server.URL+"/range/", slog.New(slog.NewTextHandler(logs, nil)))

	for name, tc := range map[string]struct {
		answer   string
		breached bool
	}{
		"listed":     {"0000:4\r\n" + rest + ":12\r\n", true},
		"lowercase":  {strings.ToLower(rest) + ":1\n", true},
		"padding":    {rest + ":0\r\n", false},
		"not listed": {"0000:4\r\n" + rest[1:] + "0:2\r\n", false},
		"empty":      {"", false},
	} {
		answer = tc.answer
		if got := api.Breached(t.Context(), known); got != tc.breached {
			t.Errorf("%s: got %v", name, got)
		}
		if len(asked) != len("/range/")+5 {
			t.Errorf("%s: asked %q", name, asked)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("log: %s", logs)
	}

	// Trouble lets the password through, without the prefix in the log.
	for name, breakIt := range map[string]func(){
		"status":    func() { status = http.StatusServiceUnavailable },
		"long line": func() { status, answer = http.StatusOK, strings.Repeat("x", maxAnswer) },
		"down":      server.Close,
	} {
		logs.Reset()
		breakIt()
		if api.Breached(t.Context(), known) {
			t.Errorf("%s: breached", name)
		}
		if out := logs.String(); !strings.Contains(out, "not checked") || strings.Contains(out, asked[len("/range/"):]) {
			t.Errorf("%s: log %s", name, out)
		}
	}
	logs.Reset()
	if NewRangeAPI("://", slog.New(slog.NewTextHandler(logs, nil))).Breached(t.Context(), known) || !strings.Contains(logs.String(), "unusable") {
		t.Fatalf("log: %s", logs)
	}
	if (Off{}).Breached(t.Context(), known) {
		t.Fatal("Off knows of a breach")
	}
}

func TestDoNotRedirectPasswordChecks(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			t.Error("followed redirect")
			return
		}
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer s.Close()
	NewRangeAPI(s.URL, slog.New(slog.DiscardHandler)).Breached(t.Context(), known)
}
