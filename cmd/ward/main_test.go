package main

import (
	"errors"
	"flag"
	"os"
	"testing"
)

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
