package usecase

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

type secret struct{ Password string }

type handler struct{ err error }

func (h handler) Handle(context.Context, secret) (int, error) { return 7, h.err }

func TestLoggingNamesOperationsNotFields(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	failure := errors.New("boom")
	in := secret{Password: "hunter2-hunter2"}

	for _, h := range []interface {
		Handle(context.Context, secret) (int, error)
	}{
		LogCommand[secret, int]("demo.save", handler{}, logger),
		LogQuery[secret, int]("demo.load", handler{}, logger),
	} {
		if n, err := h.Handle(t.Context(), in); n != 7 || err != nil {
			t.Fatal("the result was lost")
		}
	}
	if _, err := LogCommand[secret, int]("demo.save", handler{err: failure}, logger).Handle(t.Context(), in); !errors.Is(err, failure) {
		t.Fatal("the error was lost")
	}

	out := logs.String()
	if strings.Contains(out, in.Password) {
		t.Fatal("a decorator logged a field")
	}
	for _, want := range []string{"command=demo.save", "query=demo.load", "use case failed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}
