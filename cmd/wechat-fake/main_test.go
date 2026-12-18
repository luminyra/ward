package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func noEnv(string) string { return "" }

func TestParse(t *testing.T) {
	cfg, err := parse([]string{"-app", "wxa:s", "-app", "wxb:t:acme"}, noEnv, io.Discard)
	if err != nil || cfg.addr != ":12113" || cfg.apps["wxa"].Secret != "s" || cfg.apps["wxb"].Platform != "acme" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
	env := map[string]string{"WECHAT_FAKE_APPS": "wxa:s, wxb:t:acme", "WECHAT_FAKE_ADDR": ":1"}
	cfg, err = parse(nil, func(k string) string { return env[k] }, io.Discard)
	if err != nil || cfg.addr != ":1" || len(cfg.apps) != 2 || cfg.apps.String() != "2 apps" {
		t.Fatalf("from the environment: %+v, %v", cfg, err)
	}
	for name, args := range map[string][]string{
		"no app":     nil,
		"a bad app":  {"-app", "wxa"},
		"too many":   {"-app", "a:b:c:d"},
		"arguments":  {"-app", "wxa:s", "more"},
		"an unknown": {"-nope"},
	} {
		if _, err := parse(args, noEnv, io.Discard); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := parse(nil, func(k string) string { return map[string]string{"WECHAT_FAKE_APPS": "bad"}[k] }, io.Discard); err == nil {
		t.Error("a bad WECHAT_FAKE_APPS was taken")
	}
	if _, err := parse([]string{"-h"}, noEnv, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: %v", err)
	}
}

func TestRun(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"-addr", "127.0.0.1:0", "-app", "wxa:s"}, noEnv, io.Discard, ready) }()
	var addr net.Addr
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("not ready")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String()+"/sns/userinfo", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "errcode") {
		t.Fatalf("got %s", body)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"-addr", "nope:-1", "-app", "wxa:s"}, noEnv, io.Discard, nil); err == nil {
		t.Fatal("a bad address was taken")
	}
	if err := run(t.Context(), nil, noEnv, io.Discard, nil); err == nil {
		t.Fatal("no app was taken")
	}
}
