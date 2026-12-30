package apps_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/ward/sdk/go/apps"
)

func TestWardKey(t *testing.T) {
	keys, err := safe.ParseKeyring("1:" + strings.Repeat("A", 43) + "=")
	if err != nil {
		t.Fatal(err)
	}
	sealed, hint, err := apps.SealWardKey(keys, "shop", "sk_secret-of-shop")
	if err != nil || sealed == "" || strings.Contains(sealed, "secret") || hint != stored.Hint("sk_secret-of-shop") {
		t.Fatalf("%q, %q, %v", sealed, hint, err)
	}
	if key, err := apps.OpenWardKey(keys, "shop", sealed); err != nil || key != "sk_secret-of-shop" {
		t.Errorf("%q, %v", key, err)
	}
	if key, err := apps.OpenWardKey(keys, "blog", sealed); !errors.Is(err, stored.ErrSealed) || key != "" {
		t.Errorf("in the row of another app: %q, %v", key, err)
	}
	if sealed, hint, err := apps.SealWardKey(keys, "shop", ""); err != nil || sealed != "" || hint != "" {
		t.Errorf("no key: %q, %q, %v", sealed, hint, err)
	}
	if key, err := apps.OpenWardKey(keys, "shop", ""); err != nil || key != "" {
		t.Errorf("no key: %q, %v", key, err)
	}

	// What the services sealed before this package did, each with a function of
	// its own, is this: neither the binding nor the name may change.
	if got := apps.WardKeyBinding("shop"); got != "ward\x00shop" {
		t.Errorf("binding %q", got)
	}
	before, err := stored.Seal(keys, "ward\x00shop", nil, map[string]string{"ward_key": "rk_old"})
	if err != nil {
		t.Fatal(err)
	}
	if key, err := apps.OpenWardKey(keys, "shop", before.Sealed); err != nil || key != "rk_old" {
		t.Errorf("sealed before: %q, %v", key, err)
	}
	if after, _, err := apps.SealWardKey(keys, "shop", "rk_new"); err != nil {
		t.Error(err)
	} else if values, err := (stored.Values{Sealed: after}).Secrets(keys, "ward\x00shop"); err != nil || len(values) != 1 || values["ward_key"] != "rk_new" {
		t.Errorf("a service of before reads %v, %v", values, err)
	}
}

func TestIsWardKey(t *testing.T) {
	for key, want := range map[string]bool{
		"sk_a": true, "rk_a": true, "sk_" + strings.Repeat("a", 253): true,
		"": false, "pk_a": false, "sk_a b": false, "sk_a\n": false, "sk_é": false, "sk_" + strings.Repeat("a", 254): false,
	} {
		if apps.IsWardKey(key) != want {
			t.Errorf("%q: %v", key, !want)
		}
	}
}

func TestBackendKey(t *testing.T) {
	if got := apps.KeyDigest("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error(got)
	}
	for name, want := range map[string]bool{
		"shop's API": true, strings.Repeat("é", 64): true,
		"": false, "  ": false, strings.Repeat("é", 65): false, "a\nb": false, "a\xff": false,
	} {
		if apps.IsKeyName(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}
