package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/admin"
	"github.com/luminyra/ward/internal/auth"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

func TestTransportAssembly(t *testing.T) {
	const platformID = "01920000-0000-7000-8000-000000000001"
	cfg := config.Config{Issuer: "https://ward.test", Audience: []string{"api"}, AccessTTL: time.Minute,
		HTTPAddr: "127.0.0.1:0", GRPCAddr: "127.0.0.1:0"}
	ident := new(identity)
	if _, err := ident.sign(t.Context(), seal.Token{}); !errors.Is(err, errIdentityUnavailable) {
		t.Fatal("token signing was permitted before initialization")
	}
	if _, err := ident.authenticate(t.Context(), ""); !errors.Is(err, errIdentityUnavailable) {
		t.Fatal("authentication was permitted before initialization")
	}
	if _, err := ident.tenant(t.Context(), nil, nil, nil); !errors.Is(err, errIdentityUnavailable) {
		t.Fatal("tenant checks ran before initialization")
	}
	if err := ident.initialize(cfg, nil, platformID, nil); !errors.Is(err, errIdentityUnavailable) {
		t.Fatal("initialization accepted an empty key ring")
	}
	w := httptest.NewRecorder()
	ident.serveJWKS(w, httptest.NewRequest(http.MethodGet, "/.well-known/jwks.json", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatal("uninitialized JWKS did not indicate temporary unavailability")
	}

	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal("cannot generate fixture signing key")
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil || ident.initialize(cfg, ring, platformID, nil) != nil {
		t.Fatal("cannot initialize fixture identity")
	}
	token, err := ident.sign(t.Context(), seal.Token{Subject: platformID, Tenant: platformID, Audience: cfg.Audience, Scopes: []string{"ward.me"}})
	if err != nil || token == "" {
		t.Fatal("initialized identity cannot sign")
	}
	limiter, err := resil.NewLimiter(resil.LimiterConfig{Rate: 1, Burst: 2})
	if err != nil {
		t.Fatal("cannot initialize fixture limiter")
	}
	logger := newLogger(io.Discard)
	app := srv.New(srv.Config{Logger: logger})
	authService := auth.New(nil, nil, limiter, cfg, nil, ident.sign, nil)
	network, err := newTransports(app, cfg, ident, authService, admin.New(nil, nil, nil, nil), limiter, telemetry.New(), logger)
	if err != nil {
		t.Fatal("cannot construct Ward service transports")
	}
	defer network.grpc.Close()
	defer network.http.Close()
	if len(network.grpc.Server().GetServiceInfo()) != 9 {
		t.Fatal("expected eight Ward gRPC services and the health service")
	}
	if err := network.http.Start(t.Context()); err != nil {
		t.Fatal("cannot start the HTTP transport")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	for _, tc := range []struct {
		name, route, token string
		code               int
	}{
		{"liveness", "/livez", "", http.StatusOK},
		{"readiness-before-application-start", "/readyz", "", http.StatusServiceUnavailable},
		{"jwks", "/.well-known/jwks.json", "", http.StatusOK},
		{"guarded", "/v1/me/sessions", "", http.StatusUnauthorized},
		{"validated", "/v1/me/sessions?order_by=invalid", token, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+network.http.Addr().String()+tc.route, nil)
			if err != nil {
				t.Fatal("cannot construct the fixture request")
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal("cannot call the Ward transport")
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.code {
				t.Fatalf("response status = %d, want %d", resp.StatusCode, tc.code)
			}
			if tc.name == "jwks" {
				b, err := io.ReadAll(resp.Body)
				if err != nil || !strings.Contains(string(b), key.ID) || resp.Header.Get("Cache-Control") != "public, max-age=300" {
					t.Fatal("JWKS was not served by Seal with the configured cache policy")
				}
			}
		})
	}
}

func TestProcessRejectsIncompleteConfiguration(t *testing.T) {
	proc, err := New(config.Config{}, nil, nil, io.Discard, nil)
	if proc != nil || err == nil {
		t.Fatal("process accepted incomplete configuration")
	}
}

func TestMigrationFailurePreventsListenerStart(t *testing.T) {
	const fixturePassword = "synthetic-migration-database-credential"
	const bootstrapPassword = "synthetic-migration-bootstrap-credential"
	dsn := url.URL{Scheme: "postgres", User: url.UserPassword("ward", fixturePassword), Path: "/ward"}
	dsn.RawQuery = url.Values{"host": {t.TempDir()}, "sslmode": {"disable"}}.Encode()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x37}, 32))
	for name, value := range map[string]string{
		"WARD_DATABASE_URL": dsn.String(), "WARD_ISSUER": "http://127.0.0.1:8080", "WARD_KEK": key,
		"WARD_KEK_PREVIOUS": "", "WARD_NATS_URL": "nats://127.0.0.1:4222", "WARD_HTTP_ADDR": "127.0.0.1:0",
		"WARD_GRPC_ADDR": "127.0.0.1:0", "WARD_BOOTSTRAP_PASSWORD": bootstrapPassword,
	} {
		t.Setenv(name, value)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal("cannot load test configuration")
	}
	var logs bytes.Buffer
	bootstrapCalled := false
	broker := dove.NewMemory()
	defer broker.Close()
	p, err := New(cfg, func(context.Context, *store.Store, *secret.Passwords) error {
		bootstrapCalled = true
		return nil
	}, broker, &logs, nil)
	if err != nil {
		t.Fatal("cannot prepare the service for startup")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err = p.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "database migration failed") || bootstrapCalled ||
		p.app.Ready() || p.HTTPAddr() != nil || p.GRPCAddr() != nil {
		t.Fatal("migration failure did not stop startup before tenant initialization and listeners")
	}
	for _, secret := range []string{fixturePassword, bootstrapPassword, key} {
		if strings.Contains(logs.String(), secret) || strings.Contains(err.Error(), secret) {
			t.Fatal("process startup exposed a fixture credential")
		}
	}
}
