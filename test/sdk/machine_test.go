//go:build sdk_source

// Package sdk tests the SDK of this tree against ward's own code, before
// either is released. ward's go.mod names a released SDK, so only make
// sdk-ward, a part of make check, builds these tests: with both modules in a
// workspace of its own.
package sdk

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/port/oidc"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
	ward "github.com/luminyra/ward/sdk/go"
)

// store keeps one machine and the assertions it used, and runs transactions
// and counts requests without limits.
type store struct {
	machine.Repository
	machine *machine.Machine

	mu   sync.Mutex
	used map[string]bool
}

func (s *store) Get(_ context.Context, id uuid.UUID) (*machine.Machine, error) {
	if id != s.machine.ID() {
		return nil, machine.ErrNotFound
	}
	return s.machine, nil
}

func (s *store) UseAssertion(_ context.Context, _ uuid.UUID, id string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[id] {
		return machine.ErrReplayed
	}
	s.used[id] = true
	return nil
}

func (s *store) KeyUsed(context.Context, uuid.UUID, string, time.Time) error { return nil }

func (s *store) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *store) AllowMachine(context.Context, uuid.UUID) error { return nil }

func (s *store) Allow(string) bool { return true }

// A machine names ward by its issuer and finds it at TokenURL, whatever the
// two have in common; ward refuses what was signed for another issuer.
func TestMachineTokensAtWardsTokenEndpoint(t *testing.T) {
	const public, local = "https://auth.example.test", "http://localhost:18081"
	for name, tc := range map[string]struct {
		issuer        string // ward's own
		config, wrong ward.MachineConfig
	}{
		"a public issuer": {
			issuer: public,
			config: ward.MachineConfig{Issuer: public},
			wrong:  ward.MachineConfig{Issuer: local, TokenURL: public + "/oauth2/token"},
		},
		"a public issuer with a slash": {
			issuer: public,
			config: ward.MachineConfig{Issuer: public + "/"},
			wrong:  ward.MachineConfig{Issuer: "https://elsewhere.example.test", TokenURL: public + "/oauth2/token"},
		},
		"a local issuer behind a public address": {
			issuer: local,
			config: ward.MachineConfig{Issuer: local, TokenURL: public + "/oauth2/token"},
			wrong:  ward.MachineConfig{Issuer: public},
		},
	} {
		t.Run(name, func(t *testing.T) {
			key, pem, err := ward.GenerateMachineKey()
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			registered, err := machine.NewKey(pem, "laptop", nil, now)
			if err != nil {
				t.Fatal(err)
			}
			appID, id := uuid.NewV7(), uuid.NewV7()
			ring, client := serve(t, tc.issuer, &store{used: map[string]bool{}, machine: machine.Restore(
				machine.New{ID: id, AppID: appID, PoolID: appID, Kind: "agent", Name: "Helper"}, false, now, now, []*machine.Key{registered})})

			token := func(cfg ward.MachineConfig) (string, error) {
				cfg.MachineID, cfg.Key, cfg.Client = machine.FormatID(id), key, client
				tokens, err := ward.NewMachineTokens(cfg)
				if err != nil {
					t.Fatal(err)
				}
				return tokens.Token(t.Context())
			}
			access, err := token(tc.config)
			if err != nil {
				t.Fatal(err)
			}
			verifier, err := seal.NewVerifier(seal.VerifierConfig{Issuer: tc.issuer, Audience: []string{appID.String()}, Keys: ring, Types: []string{seal.AccessTokenType}})
			if err != nil {
				t.Fatal(err)
			}
			if c, err := verifier.Verify(t.Context(), access); err != nil || c.Subject != machine.FormatID(id) {
				t.Fatalf("access token of %q: %v", c.Subject, err)
			}
			_, err = token(tc.wrong)
			if refused, ok := errors.AsType[*ward.TokenError](err); !ok || refused.Status != http.StatusUnauthorized || refused.Code != "invalid_client" {
				t.Fatalf("signed for %s: %v", tc.wrong.Issuer, err)
			}
		})
	}
}

// serve runs ward's token endpoint as issuer, and returns its keys and a client
// that reaches it at https://auth.example.test and nowhere else.
func serve(t *testing.T, issuer string, s *store) (*seal.KeyRing, *http.Client) {
	t.Helper()
	ring := func() *seal.KeyRing {
		key, err := seal.GenerateKey("ES256")
		if err != nil {
			t.Fatal(err)
		}
		r, err := seal.NewKeyRing(key)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	keys := jwt.Keys{Access: ring(), ID: ring()}
	clk := clock.System{}
	// As internal/ward wires them.
	signer, err := jwt.NewMachines(issuer, oidc.TokenURL(issuer), keys, 15*time.Minute, clk)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := rpc.Translations()
	if err != nil {
		t.Fatal(err)
	}
	provider, err := oidc.New(oidc.Config{
		Issuer: issuer, Messages: messages, Clients: s, Clock: clk, Logger: slog.New(slog.DiscardHandler),
		Machines: &machines.Service{Machines: s, Tokens: signer, Assertions: signer, Throttle: s, Tx: s, Clock: clk},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	const route = "POST /oauth2/token"
	mux.Handle(route, provider.Handlers()[route])
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)

	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: transport.TLSClientConfig.RootCAs, ServerName: "example.com"} // the test certificate's
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "auth.example.test:443" {
			return nil, errors.New("asked for a token at " + addr)
		}
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}
	return keys.Access, &http.Client{Transport: transport, Timeout: 10 * time.Second}
}
