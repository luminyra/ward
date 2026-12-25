// Command ward serves the ward API over gRPC and HTTP/JSON.
//
//	ward -config /etc/ward/ward.toml        serve
//	ward check -config /etc/ward/ward.toml  validate the configuration and exit
//	ward bootstrap -config /etc/ward/ward.toml -console https://ward.example.com -admin root
//
// The last gives ward its first administrator, who signs in to the web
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
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/ward"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], os.Stdout, nil) })
}

func run(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "check":
		return check(ctx, args[1:], stdout, lookup)
	case "bootstrap":
		return runBootstrap(ctx, args[1:], stdout, os.Stderr)
	}
	return serve(ctx, args, stdout, lookup)
}

// check reports every problem of the configuration it can find without
// starting ward, as a usage error, which srv.Main ends with exit status 2.
func check(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	program, _ := ward.Program(lookup)
	program.Output = stdout
	cfg, err := program.Load[ward.Config](args)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err == nil {
		err = ward.Check(ctx, cfg)
	}
	if err != nil {
		return srv.UsageError(fmt.Errorf("invalid configuration:\n%w", err))
	}
	_, err = fmt.Fprintf(stdout, "configuration ok: %d service accounts, %d webhooks\n", len(cfg.Services.Accounts), len(cfg.Webhooks))
	return err
}

// serve serves until ctx ends. An invalid configuration is reported on
// standard error, every problem on its own line.
func serve(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) (err error) {
	live, err := ward.WatchConfig(args, lookup)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return srv.UsageError(fmt.Errorf("invalid configuration:\n%w", err))
	}
	cfg := *live.Get()
	logger := ward.NewLogger(cfg.Log, stdout)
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
