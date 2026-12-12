package app

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/luminyra/dove"
	"github.com/luminyra/obs"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/sl"
	"github.com/luminyra/tick"
)

func newLogger(out io.Writer) *slog.Logger {
	base := slog.NewJSONHandler(out, nil)
	redact := sl.Redact(
		"password", "current_password", "new_password", "bootstrap_password",
		"refresh_token", "access_token", "client_secret", "authorization",
		"private_key", "kek", "kek_previous", "query",
	)
	h := sl.Chain(base, sl.FormatMiddleware(redact))
	return slog.New(obs.NewHandler(h, telemetry.TraceLogAttrs, seal.LogAttrs, dove.LogAttrs, tick.LogAttrs))
}

func accessLog(logger *slog.Logger, handler http.Handler) http.Handler {
	return sl.HTTPMiddleware(logger, sl.HTTPConfig{})(handler)
}
