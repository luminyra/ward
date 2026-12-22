// Command ward serves the ward API over gRPC and HTTP/JSON.
//
//	ward -config /etc/ward/ward.toml
//	ward bootstrap -config /etc/ward/ward.toml -console https://ward.example.com -admin root
//
// The second gives ward its first administrator, who signs in to the web
// console, and with -recover lets one back in who is locked out.
//
// ward reads its configuration from a Consul key when WARD_CONSUL_KEY is
// set, then the TOML file that -config or WARD_CONFIG names, then WARD_
// variables. It reloads it on SIGHUP and when the Consul key changes. Run
// ward -h for every setting; deploy/ward.toml documents them.
package main

import (
	"context"
	"errors"
	"flag"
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
	if len(os.Args) > 1 && os.Args[1] == "bootstrap" {
		return runBootstrap(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	live, err := ward.WatchConfig(os.Args[1:], nil)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return srv.UsageError(fmt.Errorf("invalid configuration:\n%w", err))
	}
	cfg := *live.Get()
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
	service.Watch(live)
	return service.Run(ctx)
}
