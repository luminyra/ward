package app

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecretFieldsAndHTTPInputsAreRedacted(t *testing.T) {
	var output bytes.Buffer
	logger := newLogger(&output)
	inputs := map[string]string{
		"password":           "synthetic-password-original",
		"current_password":   "synthetic-current-password",
		"new_password":       "synthetic-new-password",
		"bootstrap_password": "synthetic-bootstrap-credential",
		"refresh_token":      "synthetic-refresh-credential",
		"access_token":       "synthetic-access-credential",
		"client_secret":      "synthetic-client-credential",
		"authorization":      "synthetic-bearer-credential",
		"private_key":        "synthetic-private-key",
		"kek":                "synthetic-encryption-master-key",
		"kek_previous":       "synthetic-previous-master-key",
	}
	attrs := make([]slog.Attr, 0, len(inputs))
	for key, value := range inputs {
		attrs = append(attrs, slog.String(key, value))
	}
	logger.Info("credential fixture", slog.GroupAttrs("input", attrs...))
	access := accessLog(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	req := httptest.NewRequest(http.MethodPost, "/oauth2/token?access_token="+inputs["access_token"],
		strings.NewReader("password="+inputs["password"]))
	req.Header.Set("Authorization", "Basic "+inputs["authorization"])
	access.ServeHTTP(httptest.NewRecorder(), req)

	for _, secret := range inputs {
		if bytes.Contains(output.Bytes(), []byte(secret)) {
			t.Fatal("a fixture credential appeared in the logs")
		}
	}
	if !bytes.Contains(output.Bytes(), []byte("/oauth2/token")) || !bytes.Contains(output.Bytes(), []byte("*******")) {
		t.Fatal("the access log and structured redaction were not active")
	}
}
