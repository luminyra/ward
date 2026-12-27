package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/application/bootstrap"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestBootstrapCommandLine(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no console":       {[]string{"-admin", "root"}, "needs -console and -admin"},
		"no administrator": {[]string{"-console", "https://ward.example.com"}, "needs -console and -admin"},
		"unknown flag":     {[]string{"-password", "x"}, "not defined"},
		"an argument":      {[]string{"root"}, `unexpected argument "root"`},
		"no configuration": {[]string{"-console", "https://ward.example.com", "-admin", "root"}, "invalid configuration"},
	} {
		var out bytes.Buffer
		if err := runBootstrap(t.Context(), tc.args, &out, io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() > 0 {
			t.Errorf("%s: %v, printed %q", name, err, out.String())
		}
	}
	if err := runBootstrap(t.Context(), []string{"-h"}, io.Discard, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: %v", err)
	}
}

func TestBootstrapReport(t *testing.T) {
	r := bootstrap.Request{ConsoleURL: "https://ward.example.com"}
	done := bootstrap.Result{ClientID: app.ConsoleID, Username: "root", Password: "SECRET"}
	var out bytes.Buffer
	if err := report(&out, r, done, "https://auth.example.com"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SECRET", "root", `{"client_id":"` + app.ConsoleID.String() + `","issuer":"https://auth.example.com","services":{"ward":{"server":"/api/ward/"}}}`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in %s", want, out.String())
		}
	}
	out.Reset()
	done.Password = ""
	if err := report(&out, r, done, "https://auth.example.com"); err != nil || !strings.Contains(out.String(), "unchanged") {
		t.Errorf("%v: %s", err, out.String())
	}
}

func TestRunRefusesIncompleteConfig(t *testing.T) {
	if err := run(t.Context(), nil, io.Discard, noEnv); !isUsageError(err) {
		t.Fatal("ward started without signing keys")
	}
	if err := run(t.Context(), []string{"-h"}, io.Discard, noEnv); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("-h: %v", err)
	}
}

// isUsageError reports whether srv.Main ends the command with exit status 2.
func isUsageError(err error) bool {
	return reflect.TypeOf(err) == reflect.TypeOf(srv.UsageError(errors.New("")))
}

// noEnv is an empty environment.
func noEnv(string) (string, bool) { return "", false }

func TestCheck(t *testing.T) {
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	file := func(root, keys string) string {
		path := filepath.Join(t.TempDir(), "ward.toml")
		doc := root + `
issuer = "https://auth.example.test"
[database]
url = "postgres://ward:SECRET@127.0.0.1:1/ward"
[tokens]
signing_keys = """` + keys + `"""
[smtp]
addr = "127.0.0.1:1"
from = "no-reply@example.test"
`
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	var out bytes.Buffer
	good := file("", key)
	if err := run(t.Context(), []string{"check", "-config", good}, &out, noEnv); err != nil || out.String() != "configuration ok: 0 service accounts, 0 webhooks\n" {
		t.Fatalf("%v, printed %q", err, out.String())
	}
	cofferEnv := func(name string) (string, bool) { return "", name == "WARD_COFFER_ORIGIN" }
	for name, tc := range map[string]struct {
		args   []string
		lookup func(string) (string, bool)
		want   string
	}{
		"nothing":                   {nil, noEnv, "issuer"},
		"an argument":               {[]string{"-config", good, "now"}, noEnv, `unexpected argument "now"`},
		"coffer_origin":             {[]string{"-config", file(`coffer_origin = "https://coffer.example.test"`, key)}, noEnv, "coffer_origin is gone"},
		"an empty coffer_origin":    {[]string{"-config", file(`coffer_origin = ""`, key)}, noEnv, "coffer_origin is gone"},
		"WARD_COFFER_ORIGIN":        {[]string{"-config", good}, cofferEnv, "WARD_COFFER_ORIGIN: coffer_origin is gone"},
		"what only startup reports": {[]string{"-config", file("", "SECRET")}, noEnv, "tokens.signing_keys"},
		"a secret without quotes":   {[]string{"-config", file("admin_token = SECRET", key)}, noEnv, "line 1: invalid value; put strings in quotes"},
	} {
		out.Reset()
		err := run(t.Context(), append([]string{"check"}, tc.args...), &out, tc.lookup)
		if err == nil || !strings.Contains(err.Error(), "invalid configuration:\n") || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "SECRET") || out.Len() > 0 {
			t.Errorf("%s: %v, printed %q", name, err, out.String())
		}
		if !isUsageError(err) {
			t.Errorf("%s: %T does not end ward with exit status 2", name, err)
		}
	}
	out.Reset()
	if err := run(t.Context(), []string{"check", "-h"}, &out, noEnv); !errors.Is(err, flag.ErrHelp) || !strings.Contains(out.String(), "WARD_ISSUER") {
		t.Errorf("-h: %v, printed %d bytes", err, out.Len())
	}
}
