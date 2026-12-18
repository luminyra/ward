// Command wechat-fake is a fake of the parts of WeChat that ward signs users
// in with, so that a development or test platform offers WeChat login
// without a WeChat Open Platform account. It is NOT WeChat: it asks no one
// to scan anything, and whoever types a user name on its page signs in as
// that user. Never point a production ward at it.
//
// It serves the authorization pages of open.weixin.qq.com, a website app's
// /connect/qrconnect and an Official Account's /connect/oauth2/authorize, as
// a page that asks for a user name, and the endpoints of api.weixin.qq.com
// that trade the code: /sns/oauth2/access_token and /sns/userinfo. A user's
// openid in an app and unionid on a platform are derived from their user
// name, so that they stay the same across restarts.
//
// Each -app is appid:secret, or appid:secret:platform for an app bound to a
// WeChat Open Platform account, whose users get unionids:
//
//	wechat-fake -addr :12113 -app wxopen0000000001:open-secret:acme -app wxmp00000000000001:mp-secret:acme
//
// Then set ward's wechat.open_url and wechat.api_url to the fake's URL, as
// browsers and ward reach it. Every flag may come from a WECHAT_FAKE_
// variable instead, such as WECHAT_FAKE_APPS, apps separated by commas.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/luminyra/ward/internal/adapter/wechat/wechattest"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stderr, nil)
	stop()
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(os.Stderr, "wechat-fake:", err)
		}
		os.Exit(2)
	}
}

// apps is the -app flag, which repeats.
type apps map[string]wechattest.App

func (a apps) String() string { return fmt.Sprint(len(a), " apps") }

func (a apps) Set(s string) error {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" {
		return errors.New("an app is appid:secret or appid:secret:platform")
	}
	app := wechattest.App{Secret: parts[1]}
	if len(parts) == 3 {
		app.Platform = parts[2]
	}
	a[parts[0]] = app
	return nil
}

type config struct {
	addr string
	apps apps
}

func parse(args []string, getenv func(string) string, out io.Writer) (config, error) {
	cfg := config{apps: apps{}}
	fs := flag.NewFlagSet("wechat-fake", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(out, "Usage: wechat-fake [flags]\n\nA fake of WeChat's web sign-in for development and test platforms.\nIt is NOT WeChat: never use it in production.")
		fs.PrintDefaults()
	}
	addr := getenv("WECHAT_FAKE_ADDR")
	if addr == "" {
		addr = ":12113"
	}
	fs.StringVar(&cfg.addr, "addr", addr, "listen address")
	fs.Var(cfg.apps, "app", "a WeChat app, appid:secret or appid:secret:platform; repeat for more")
	if env := getenv("WECHAT_FAKE_APPS"); env != "" {
		for app := range strings.SplitSeq(env, ",") {
			if err := cfg.apps.Set(strings.TrimSpace(app)); err != nil {
				return cfg, fmt.Errorf("WECHAT_FAKE_APPS: %w", err)
			}
		}
	}
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	if len(cfg.apps) == 0 {
		return cfg, errors.New("name at least one -app")
	}
	return cfg, nil
}

// run serves the fake until ctx ends. ready, if set, is told the address it
// listens on.
func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer, ready chan<- net.Addr) error {
	cfg, err := parse(args, getenv, out)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(out, nil))
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.addr)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: wechattest.New(cfg.apps).Handler(), ReadHeaderTimeout: 10 * time.Second}
	logger.Info("wechat-fake is serving; it is NOT WeChat", "addr", listener.Addr().String(), "apps", len(cfg.apps))
	if ready != nil {
		ready <- listener.Addr()
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return server.Shutdown(shutdown)
}
