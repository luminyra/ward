package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"testing"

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
	for _, want := range []string{"SECRET", "root", `{"client_id":"` + app.ConsoleID.String() + `","issuer":"https://auth.example.com"}`} {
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
	args := os.Args
	t.Cleanup(func() { os.Args = args })

	os.Args = []string{"ward"}
	if err := run(t.Context()); err == nil {
		t.Fatal("ward started without signing keys")
	}
	os.Args = []string{"ward", "-h"}
	if err := run(t.Context()); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("-h: %v", err)
	}
}
