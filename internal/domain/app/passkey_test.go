package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestPasskeys(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetAllowedOrigins([]string{"https://app.example.com", "https://example.com", "https://elsewhere.org", "http://localhost:3000"}); err != nil {
		t.Fatal(err)
	}
	if a.Passkeys().RPID != "" || len(a.PasskeyOrigins()) != 0 {
		t.Fatal("passkeys are on")
	}

	// The allowed origins on the domain, and the domain itself.
	if err := a.SetPasskeys(" Example.com ", nil); err != nil {
		t.Fatal(err)
	}
	if got := a.PasskeyOrigins(); a.Passkeys().RPID != "example.com" || !slices.Equal(got, []string{"https://example.com", "https://app.example.com"}) {
		t.Fatalf("got %v", got)
	}

	android := "android:apk-key-hash:47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"
	// An Android app comes on top of the web origins.
	if err := a.SetPasskeys("example.com", []string{android}); err != nil {
		t.Fatal(err)
	}
	if got := a.PasskeyOrigins(); !slices.Equal(got, []string{"https://example.com", "https://app.example.com", android}) {
		t.Fatalf("got %v", got)
	}
	if err := a.SetPasskeys("example.com", []string{"https://App.example.com:443", android, "https://app.example.com"}); err != nil {
		t.Fatal(err)
	}
	// Web origins named replace the default ones.
	if !slices.Equal(a.Passkeys().Origins, []string{android, "https://app.example.com"}) ||
		!slices.Equal(a.PasskeyOrigins(), []string{"https://app.example.com", android}) {
		t.Fatalf("got %v", a.PasskeyOrigins())
	}
	if err := a.SetPasskeys("localhost", []string{"http://localhost:3000"}); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		rpID    string
		origins []string
		reason  string
	}{
		"a URL":                  {"https://example.com", nil, "INVALID_RP_ID"},
		"a port":                 {"example.com:443", nil, "INVALID_RP_ID"},
		"an address":             {"10.0.0.1", nil, "INVALID_RP_ID"},
		"a top-level domain":     {"com", nil, "INVALID_RP_ID"},
		"an empty label":         {"example..com", nil, "INVALID_RP_ID"},
		"a leading hyphen":       {"-a.com", nil, "INVALID_RP_ID"},
		"another domain":         {"example.com", []string{"https://example.org"}, "INVALID_PASSKEY_ORIGIN"},
		"a suffix of a label":    {"example.com", []string{"https://notexample.com"}, "INVALID_PASSKEY_ORIGIN"},
		"not an origin":          {"example.com", []string{"example.com"}, "INVALID_PASSKEY_ORIGIN"},
		"two origins in one":     {"example.com", []string{"https://example.com,www.example.com"}, "INVALID_PASSKEY_ORIGIN"},
		"a short Android hash":   {"example.com", []string{"android:apk-key-hash:AAAA"}, "INVALID_PASSKEY_ORIGIN"},
		"origins without domain": {"", []string{"https://example.com"}, "NEEDS_RP_ID"},
	} {
		err := a.SetPasskeys(tc.rpID, tc.origins)
		if invalid, ok := errors.AsType[*veto.Error](err); !ok || invalid.Violations[0].Reason != tc.reason {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if a.Passkeys().RPID != "localhost" {
		t.Error("a refused setting was taken")
	}
	if err := a.SetPasskeys("", nil); err != nil || a.Passkeys().RPID != "" {
		t.Fatalf("off: %v", err)
	}
}
