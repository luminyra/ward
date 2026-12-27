package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/bootstrap"
	"github.com/luminyra/ward/internal/ward"
)

// runBootstrap gives ward an administrator and prints how they sign in. Only
// what is printed to stdout holds the password; the log goes to stderr.
func runBootstrap(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	flags := flag.NewFlagSet("ward bootstrap", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var (
		config = flags.String("config", "", "ward's configuration file; default WARD_CONFIG")
		r      bootstrap.Request
	)
	flags.StringVar(&r.ConsoleURL, "console", "", "base URL of Deck, such as https://deck.example.com (required)")
	flags.StringVar(&r.Username, "admin", "", "username of the administrator, created if there is none (required)")
	flags.BoolVar(&r.Recover, "recover", false, "let an administrator who is locked out back in: a new temporary password, the account enabled, and its second factor, passkeys and connected providers removed")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return srv.UsageError(err)
	}
	if flags.NArg() > 0 {
		return srv.UsageError(fmt.Errorf("unexpected argument %q", flags.Arg(0)))
	}
	if r.ConsoleURL == "" || r.Username == "" {
		return srv.UsageError(errors.New("bootstrap needs -console and -admin; see ward bootstrap -h"))
	}
	var from []string
	if *config != "" {
		from = []string{"-config", *config}
	}
	cfg, err := ward.LoadConfig(from, nil)
	if err != nil {
		return srv.UsageError(fmt.Errorf("invalid configuration:\n%w", err))
	}
	c := ioc.New()
	ward.Register(c, cfg, ward.NewLogger(cfg.Log, stderr))
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	done, err := ward.Bootstrap(ctx, c, r)
	if _, invalid := errors.AsType[*veto.Error](err); invalid {
		return srv.UsageError(err)
	}
	if errors.Is(err, bootstrap.ErrDisabled) {
		return srv.UsageError(fmt.Errorf("%s is disabled; -recover enables the account and gives it a new password", r.Username))
	}
	if err != nil {
		return err
	}
	return report(stdout, r, done, cfg.Issuer)
}

// report prints what the administrator and the console need.
func report(w io.Writer, r bootstrap.Request, done bootstrap.Result, issuer string) error {
	password := "unchanged; -recover gives a new one"
	if done.Password != "" {
		password = done.Password + "  (temporary, shown only now: the first sign-in asks for a new one)"
	}
	console, err := json.Marshal(map[string]any{
		"issuer":    issuer,
		"client_id": done.ClientID.String(),
		"services":  map[string]any{"ward": map[string]string{"server": "/api/ward/"}},
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "console      %s\nusername     %s\npassword     %s\nconfig.json  %s\n", r.ConsoleURL, done.Username, password, console)
	return err
}
