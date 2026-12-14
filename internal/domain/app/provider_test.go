package app_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

func pemKey(t *testing.T, curve elliptic.Curve) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestProviders(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	google := app.Provider{ID: "google", Name: " Google ", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s"}
	apple := app.Provider{
		ID: "apple", Name: "Apple", Issuer: "https://appleid.apple.com", ClientID: "c", TeamID: "t", KeyID: "k",
		PrivateKey: pemKey(t, elliptic.P256()),
	}
	for _, p := range []app.Provider{google, apple} {
		if err := a.SetProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	google.Name, google.ClientID = "Google", "another"
	if err := a.SetProvider(google); err != nil {
		t.Fatal(err)
	}
	if all := a.Providers(); len(all) != 2 || all[0] != google || all[1] != apple {
		t.Fatalf("got %+v", all)
	}

	change := func(base app.Provider, fn func(*app.Provider)) app.Provider {
		fn(&base)
		return base
	}
	for name, p := range map[string]app.Provider{
		"an ID with spaces":       change(google, func(p *app.Provider) { p.ID = "my google" }),
		"no name":                 change(google, func(p *app.Provider) { p.Name = " " }),
		"a public http issuer":    change(google, func(p *app.Provider) { p.Issuer = "http://accounts.google.com" }),
		"an issuer with a query":  change(google, func(p *app.Provider) { p.Issuer += "?a=b" }),
		"no client ID":            change(google, func(p *app.Provider) { p.ClientID = "" }),
		"no secret":               change(google, func(p *app.Provider) { p.ClientSecret = "" }),
		"a secret and a key":      change(apple, func(p *app.Provider) { p.ClientSecret = "s" }),
		"a key without its team":  change(apple, func(p *app.Provider) { p.TeamID = "" }),
		"a team without a key":    change(apple, func(p *app.Provider) { p.PrivateKey = "" }),
		"a key of another curve":  change(apple, func(p *app.Provider) { p.PrivateKey = pemKey(t, elliptic.P384()) }),
		"a key that is not PEM":   change(apple, func(p *app.Provider) { p.PrivateKey = "nope" }),
		"a PEM block with no key": change(apple, func(p *app.Provider) { p.PrivateKey = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" }),
	} {
		if err := a.SetProvider(p); err == nil {
			t.Errorf("%s was taken", name)
		}
	}

	for i := range app.MaxProviders - 2 {
		if err := a.SetProvider(change(google, func(p *app.Provider) { p.ID = "p" + strconv.Itoa(i) })); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.SetProvider(change(google, func(p *app.Provider) { p.ID = "one-more" })); err == nil {
		t.Error("one more than the most was taken")
	}
	if err := a.RemoveProvider("google"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Provider("google"); ok {
		t.Error("removed, yet there")
	}
	if err := a.RemoveProvider("google"); !errors.Is(err, app.ErrUnknownProvider) {
		t.Errorf("got %v", err)
	}
}
