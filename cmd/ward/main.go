// Command ward serves the ward API over gRPC and HTTP/JSON. See
// bootstrap.Config for its environment variables.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/bootstrap"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("ward stopped", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(logger *slog.Logger) (err error) {
	cfg, err := bootstrap.LoadConfig()
	if err != nil {
		return err
	}
	c := ioc.New()
	bootstrap.Register(c, cfg, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if closeErr := c.Close(ctx); err == nil {
			err = closeErr
		}
	}()
	service, err := c.Resolve[*bootstrap.Service]()
	if err != nil {
		return err
	}
	ctx, stop := srv.SignalContext(context.Background())
	defer stop()
	return service.Run(ctx)
}
