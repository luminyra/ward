package main

import (
	"log/slog"
	"testing"
)

func TestRunRefusesIncompleteConfig(t *testing.T) {
	t.Setenv("WARD_DATABASE_URL", "")
	if err := run(slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("ward started without a database")
	}
}
