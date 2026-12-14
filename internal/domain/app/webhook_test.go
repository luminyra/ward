package app_test

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

func TestSetWebhook(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, url := range []string{
		"https://api.example.com/hooks/ward", "http://127.0.0.1:8080/h", "http://10.0.0.8/h", "http://[::1]/h",
		"http://shop-api/h", "http://shop-api.default.svc/h", "http://shop.default.svc.cluster.local/h", " https://x.internal/h ",
	} {
		hook, err := a.SetWebhook(url)
		if err != nil || hook != a.Webhook() || hook.URL != strings.TrimSpace(url) {
			t.Fatalf("%s: %+v, %v", url, hook, err)
		}
		key, err := hook.Key()
		if err != nil || len(key) != 32 || !strings.HasPrefix(hook.Secret, "whsec_") || seen[hook.Secret] {
			t.Fatalf("%s: secret %q, %v", url, hook.Secret, err)
		}
		seen[hook.Secret] = true
	}
	kept := a.Webhook()
	for _, url := range []string{
		"http://api.example.com/h", "http://93.184.216.34/h", "ftp://shop-api/h", "/hooks", "https://user:pass@x.example.com/h",
		"https://x.example.com/h#part", "https://x.example.com/" + strings.Repeat("a", 2000), "http://evil.svc.example.com/h",
	} {
		if _, err := a.SetWebhook(url); err == nil {
			t.Errorf("%s was accepted", url)
		}
	}
	if a.Webhook() != kept {
		t.Fatal("a refused URL changed the webhook")
	}
	if hook, err := a.SetWebhook(""); err != nil || hook != (app.Webhook{}) || a.Webhook() != (app.Webhook{}) {
		t.Fatalf("removal: %+v, %v", hook, err)
	}
}
