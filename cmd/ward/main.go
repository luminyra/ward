// Command ward serves the ward API over gRPC and HTTP/JSON.
//
//	ward -config /etc/ward/ward.yaml
//
// The YAML file is ward's only configuration; the environment plays no
// part. Run ward -h for every setting; deploy/ward.yaml documents them.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/ward"
)

func main() { srv.Main(run) }

// run serves until ctx ends. An invalid configuration is reported on
// standard error, every problem on its own line and no secret's value.
func run(ctx context.Context) (err error) {
	cfg, err := ward.LoadConfig(os.Args[1:])
	if err != nil {
		return srv.UsageError(fmt.Errorf("invalid configuration:\n%w", err))
	}
	logger := ward.NewLogger(cfg.Log, os.Stdout)
	slog.SetDefault(logger)
	logger.Info("ward starting", slog.Any("config", cfg))

	c := ioc.New()
	ward.Register(c, cfg, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	service, err := c.Resolve[*ward.Service]()
	if err != nil {
		return err
	}
	return service.Run(ctx)
}
