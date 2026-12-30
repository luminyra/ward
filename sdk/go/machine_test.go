package ward_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc/metadata"
)

const machineID = "machine_0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f"

// tokenEndpoint answers token requests as ward does, after checking the
// assertion with the machine's public key, and counts them.
func tokenEndpoint(t *testing.T, clock func() time.Time, public crypto.PublicKey, kid, alg string, answer func(n int64) (int, string)) (string, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	var url string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != machineID ||
			r.Form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
			t.Errorf("form: %v", r.Form)
		}
		verifier, err := seal.NewVerifier(seal.VerifierConfig{
			Issuer: machineID, Audience: []string{url + "/oauth2/token"}, Algorithms: []string{alg},
			Keys: seal.StaticKeys(map[string]any{kid: public}), Now: clock,
		})
		if err != nil {
			t.Fatal(err)
		}
		if c, err := verifier.Verify(r.Context(), r.Form.Get("client_assertion")); err != nil || c.Subject != machineID || c.ID == "" {
			t.Errorf("assertion: %+v %v", c, err)
		}
		status, body := answer(n)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	url = server.URL
	return url, &calls
}

func TestMachineTokens(t *testing.T) {
	key, public, err := ward.GenerateMachineKey()
	if err != nil || !strings.Contains(public, "PUBLIC KEY") {
		t.Fatal(public, err)
	}
	kid, err := ward.MachineKeyID(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	fail := false
	now := time.Now()
	url, calls := tokenEndpoint(t, func() time.Time { return now }, key.Public(), kid, "ES256", func(n int64) (int, string) {
		if fail {
			return http.StatusUnauthorized, `{"error":"invalid_client","error_description":"disabled"}`
		}
		return http.StatusOK, `{"access_token":"token-` + string(rune('0'+n)) + `","token_type":"Bearer","expires_in":100}`
	})
	tokens, err := ward.NewMachineTokens(ward.MachineConfig{
		Issuer: url + "/", MachineID: machineID, Key: key, Scopes: []string{"a", "b"},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if tokens.KeyID() != kid {
		t.Fatalf("key ID %q, want %q", tokens.KeyID(), kid)
	}
	get := func() (string, error) { return tokens.Token(t.Context()) }
	if got, err := get(); err != nil || got != "token-1" {
		t.Fatalf("first: %q %v", got, err)
	}
	now = now.Add(79 * time.Second)
	if got, _ := get(); got != "token-1" || calls.Load() != 1 {
		t.Fatalf("cached: %q after %d calls", got, calls.Load())
	}
	now = now.Add(2 * time.Second)
	if got, _ := get(); got != "token-2" {
		t.Fatalf("renewed: %q", got)
	}
	// While ward refuses, the unexpired token serves; then the error shows.
	fail = true
	now = now.Add(90 * time.Second)
	if got, err := get(); err != nil || got != "token-2" {
		t.Fatalf("fallback: %q %v", got, err)
	}
	now = now.Add(20 * time.Second)
	_, err = get()
	if refused, ok := errors.AsType[*ward.TokenError](err); !ok || refused.Code != "invalid_client" || refused.Status != 401 ||
		!strings.Contains(err.Error(), "disabled") {
		t.Fatalf("refused: %v", err)
	}

	for name, cfg := range map[string]ward.MachineConfig{
		"no issuer":    {MachineID: machineID, Key: key},
		"a user ID":    {Issuer: url, MachineID: "0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f", Key: key},
		"no key":       {Issuer: url, MachineID: machineID},
		"a P-384 key":  {Issuer: url, MachineID: machineID, Key: mustP384(t)},
		"a small key":  {Issuer: url, MachineID: machineID, Key: mustRSA(t, 1024)},
		"bad endpoint": {Issuer: url, MachineID: machineID, Key: key, TokenURL: "http://[::1"},
	} {
		m, err := ward.NewMachineTokens(cfg)
		if err == nil {
			_, err = m.Token(t.Context())
		}
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func mustP384(t *testing.T) crypto.Signer {
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func mustRSA(t *testing.T, bits int) crypto.Signer {
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestMachineTokenAnswers(t *testing.T) {
	_, edKey, _ := ed25519.GenerateKey(rand.Reader)
	kid, _ := ward.MachineKeyID(edKey.Public())
	for name, body := range map[string]string{
		"not JSON":      `nope`,
		"no token":      `{"expires_in":60}`,
		"no expiry":     `{"access_token":"t"}`,
		"a server down": ``,
	} {
		url, _ := tokenEndpoint(t, time.Now, edKey.Public(), kid, "EdDSA", func(int64) (int, string) { return http.StatusOK, body })
		tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: url, MachineID: machineID, Key: edKey})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tokens.Token(t.Context()); err == nil {
			t.Errorf("%s: a token", name)
		}
	}
	tokens, _ := ward.NewMachineTokens(ward.MachineConfig{Issuer: "http://127.0.0.1:1", MachineID: machineID, Key: edKey})
	if _, err := tokens.Token(t.Context()); err == nil {
		t.Error("an unreachable ward gave a token")
	}
	rsaKey := mustRSA(t, 2048)
	rsaKID, _ := ward.MachineKeyID(rsaKey.Public())
	url, _ := tokenEndpoint(t, time.Now, rsaKey.Public(), rsaKID, "RS256", func(int64) (int, string) {
		return http.StatusOK, `{"access_token":"t","expires_in":60}`
	})
	tokens, _ = ward.NewMachineTokens(ward.MachineConfig{Issuer: url, TokenURL: url + "/oauth2/token", MachineID: machineID, Key: rsaKey})
	if got, err := tokens.Token(t.Context()); err != nil || got != "t" {
		t.Errorf("RSA: %q %v", got, err)
	}
}

// TokenURL says where ward is reached, and Issuer alone which ward it is.
func TestMachineTokensAtAnotherAddress(t *testing.T) {
	const issuer = "https://auth.example.test"
	key, _, err := ward.GenerateMachineKey()
	if err != nil {
		t.Fatal(err)
	}
	var audience []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/token" {
			t.Errorf("asked at %s", r.URL.Path)
		}
		payload, err := base64.RawURLEncoding.DecodeString(strings.Split(r.FormValue("client_assertion")+"..", ".")[1])
		var claims struct {
			Audience any `json:"aud"`
		}
		if err != nil || json.Unmarshal(payload, &claims) != nil {
			t.Errorf("assertion %q: %v", payload, err)
		}
		switch aud := claims.Audience.(type) {
		case string:
			audience = append(audience, aud)
		case []any:
			for _, a := range aud {
				audience = append(audience, a.(string))
			}
		}
		_, _ = io.WriteString(w, `{"access_token":"t","expires_in":60}`)
	}))
	t.Cleanup(server.Close)
	for _, public := range []string{issuer, issuer + "/"} {
		audience = nil
		tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: public, TokenURL: server.URL + "/internal/token", MachineID: machineID, Key: key})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := tokens.Token(t.Context()); err != nil || got != "t" || len(audience) != 1 || audience[0] != issuer+"/oauth2/token" {
			t.Errorf("issuer %s: %q %v, for %q", public, got, err, audience)
		}
	}
}

func TestMachineKeys(t *testing.T) {
	key, _, _ := ward.GenerateMachineKey()
	data, err := ward.MarshalMachineKey(key)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ward.ParseMachineKey(data)
	if err != nil || !back.Public().(*ecdsa.PublicKey).Equal(key.Public()) {
		t.Fatalf("parsed %v, %v", back, err)
	}
	p384, _ := ward.MarshalMachineKey(mustP384(t))
	for name, bad := range map[string][]byte{
		"empty":       nil,
		"a public":    []byte("-----BEGIN PUBLIC KEY-----\nAA==\n-----END PUBLIC KEY-----\n"),
		"bad DER":     []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"),
		"a P-384 key": p384,
	} {
		if _, err := ward.ParseMachineKey(bad); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	if _, err := ward.MarshalMachineKey(fakeSigner{}); err == nil {
		t.Error("an unknown key marshalled")
	}
	if _, err := ward.PublicKeyPEM("not a key"); err == nil {
		t.Error("PEM of nothing")
	}
	if _, err := ward.MachineKeyID("not a key"); err == nil {
		t.Error("ID of nothing")
	}
	// The RFC 7638 example, section 3.1.
	n, _ := base64.RawURLEncoding.DecodeString("0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw")
	rfc := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
	if id, err := ward.MachineKeyID(rfc); err != nil || id != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Errorf("RFC 7638: %q %v", id, err)
	}
}

type fakeSigner struct{}

func (fakeSigner) Public() crypto.PublicKey { return "x" }
func (fakeSigner) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, errors.New("no")
}

func TestEnrollMachine(t *testing.T) {
	key, _, _ := ward.GenerateMachineKey()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/v1/machines:enroll" || !strings.Contains(body["publicKey"], "PUBLIC KEY") || body["name"] != "laptop" {
			t.Errorf("request %s %v", r.URL.Path, body)
		}
		if body["code"] != "enroll_good" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"INVALID_ENROLLMENT_CODE","detail":"used"}`)
			return
		}
		_, _ = io.WriteString(w, `{"machine":{"machineId":"`+machineID+`"},"keyId":"kid"}`)
	}))
	t.Cleanup(server.Close)
	got, err := ward.EnrollMachine(t.Context(), nil, server.URL+"/", "enroll_good", key, "laptop")
	if err != nil || got.MachineID != machineID || got.KeyID != "kid" {
		t.Fatalf("enrolled %+v, %v", got, err)
	}
	if _, err := ward.EnrollMachine(t.Context(), server.Client(), server.URL, "enroll_bad", key, "laptop"); err == nil ||
		!strings.Contains(err.Error(), "INVALID_ENROLLMENT_CODE") {
		t.Fatalf("bad code: %v", err)
	}
	if _, err := ward.EnrollMachine(t.Context(), nil, server.URL, "c", fakeSigner{}, ""); err == nil {
		t.Error("an unknown key enrolled")
	}
	if _, err := ward.EnrollMachine(t.Context(), nil, "http://[::1", "c", key, ""); err == nil {
		t.Error("a bad URL")
	}
	if _, err := ward.EnrollMachine(t.Context(), nil, "http://127.0.0.1:1", "c", key, ""); err == nil {
		t.Error("an unreachable ward")
	}
}

func TestMachineIdentity(t *testing.T) {
	url, access, _ := issuer(t)
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: url, Apps: []string{"shop"},
		GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)}})
	if err != nil {
		t.Fatal(err)
	}
	token, err := access.Sign(t.Context(), seal.Token{Subject: machineID, Audience: []string{"shop"}, Scopes: []string{"chat.write"},
		Extra: map[string]any{"principal_type": "machine", "machine_kind": "agent", "owner_id": "user-1", "device_id": "kid", "client_id": machineID}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := verifier.Verify(t.Context(), token)
	if err != nil || !id.IsMachine() || id.MachineKind != "agent" || id.OwnerID != "user-1" || id.DeviceID != "kid" || id.SessionID != "" {
		t.Fatalf("machine: %+v %v", id, err)
	}
	if user, _ := verifier.Verify(t.Context(), sign(t, access, "shop", nil)); user.IsMachine() || ward.IsMachineID(user.UserID) {
		t.Fatal("a user taken for a machine")
	}
	if ward.MachinePrefix != event.MachinePrefix {
		t.Fatal("prefix")
	}

	// Behind a gateway, a gRPC call carries the signed identity in its
	// metadata, and needs no token.
	signer, _ := pass.NewSigner(pass.SignerConfig{Secret: secret})
	md := metadata.MD{}
	if err := signer.Write(ward.MetadataCarrier(md), id.Pass()); err != nil {
		t.Fatal(err)
	}
	ctx, err := verifier.Authenticate(metadata.NewIncomingContext(t.Context(), md), "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := ward.FromContext(ctx)
	if claims, ok := seal.FromContext(ctx); !ok || claims.Subject != machineID || !got.IsMachine() || got.AppID != "shop" {
		t.Fatalf("gateway: %+v %v", got, claims)
	}
	if _, ok := pass.FromContext(ctx); !ok {
		t.Fatal("no pass identity")
	}
	carrier := ward.MetadataCarrier(md.Copy())
	if len(carrier.Keys()) == 0 || carrier.Get(pass.HeaderSubject) != machineID {
		t.Fatalf("carrier: %v", carrier)
	}
	carrier.Del(pass.HeaderSubject)
	if _, err := verifier.Authenticate(metadata.NewIncomingContext(t.Context(), metadata.MD(carrier)), "Bearer "+token); err == nil {
		t.Error("tampered metadata passed")
	}
	repeated := md.Copy()
	repeated.Append(strings.ToLower(pass.HeaderSubject), "user-2")
	if _, err := verifier.Authenticate(metadata.NewIncomingContext(t.Context(), repeated), ""); err == nil {
		t.Error("a repeated header passed")
	}
	// Without a signature, the token speaks.
	if ctx, err := verifier.Authenticate(metadata.NewIncomingContext(t.Context(), metadata.MD{}), "Bearer "+token); err != nil {
		t.Fatal(err)
	} else if got, _ := ward.FromContext(ctx); got.MachineKind != "agent" {
		t.Fatalf("token: %+v", got)
	}
	if len(ward.GatewayHeaders) != 13 {
		t.Errorf("headers: %v", ward.GatewayHeaders)
	}
}

func TestMachineEvents(t *testing.T) {
	var got []string
	events := ward.Events{Machine: func(_ context.Context, m event.Message[event.MachineData]) error {
		got = append(got, string(m.Type)+" "+m.Data.Machine.MachineID)
		return nil
	}}
	for _, typ := range []string{"machine.created", "machine.updated", "machine.deleted"} {
		body := `{"type":"` + typ + `","data":{"appId":"shop","machine":{"machineId":"m"}}}`
		if err := events.Handle(t.Context(), "evt", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(got, ",") != "machine.created m,machine.updated m,machine.deleted m" {
		t.Errorf("got %q", got)
	}
}

func TestAppEvents(t *testing.T) {
	var got []string
	events := ward.Events{App: func(_ context.Context, m event.Message[event.AppData]) error {
		got = append(got, string(m.Type)+" "+m.Data.AppID)
		return nil
	}}
	body := []byte(`{"type":"app.deleted","data":{"appId":"shop"}}`)
	if err := events.Handle(t.Context(), "evt", body); err != nil || strings.Join(got, ",") != "app.deleted shop" {
		t.Errorf("got %q, %v", got, err)
	}
	if err := (ward.Events{}).Handle(t.Context(), "evt", body); err != nil {
		t.Errorf("nobody listens: %v", err)
	}
}

// TestMachineTokensRenewInBackground is the regression test for renewals
// that held every caller up behind a slow or failing ward although the
// token in hand had not expired.
func TestMachineTokensRenewInBackground(t *testing.T) {
	key, _, _ := ward.GenerateMachineKey()
	kid, _ := ward.MachineKeyID(key.Public())
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	advance := func(d time.Duration) { clock.Add(int64(d)) }
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var failing atomic.Bool
	url, calls := tokenEndpoint(t, now, key.Public(), kid, "ES256", func(n int64) (int, string) {
		if n == 2 {
			entered <- struct{}{}
			<-release
		}
		if failing.Load() {
			return http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`
		}
		return http.StatusOK, `{"access_token":"token-` + string(rune('0'+n)) + `","expires_in":100}`
	})
	tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: url, MachineID: machineID, Key: key, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Token(t.Context()); err != nil || got != "token-1" {
		t.Fatalf("first: %q %v", got, err)
	}

	// While one caller renews, another gets the token in hand at once.
	advance(90 * time.Second)
	renewed := make(chan string, 1)
	go func() {
		got, _ := tokens.Token(t.Context())
		renewed <- got
	}()
	<-entered
	cached := make(chan string, 1)
	go func() {
		got, _ := tokens.Token(t.Context())
		cached <- got
	}()
	select {
	case got := <-cached:
		if got != "token-1" {
			t.Fatalf("during the renewal: %q", got)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("a caller waited for the renewal although its token had not expired")
	}
	close(release)
	if got := <-renewed; got != "token-2" {
		t.Fatalf("renewed: %q", got)
	}

	// After a failed renewal, ward is asked again only after a pause.
	failing.Store(true)
	advance(85 * time.Second)
	for range 3 {
		if got, err := tokens.Token(t.Context()); err != nil || got != "token-2" {
			t.Fatalf("fallback: %q %v", got, err)
		}
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("%d token requests, want 3", n)
	}
	advance(6 * time.Second)
	if got, _ := tokens.Token(t.Context()); got != "token-2" || calls.Load() != 4 {
		t.Fatalf("retry: %q after %d requests", got, calls.Load())
	}
	// Once the token expires, the error shows.
	advance(20 * time.Second)
	_, err = tokens.Token(t.Context())
	if refused, ok := errors.AsType[*ward.TokenError](err); !ok || refused.Status != http.StatusServiceUnavailable {
		t.Fatalf("expired: %v", err)
	}
}

// TestMachineTokensShareRequest checks that callers without a token share
// one request, and that a caller who gives up does not fail the others.
func TestMachineTokensShareRequest(t *testing.T) {
	key, _, _ := ward.GenerateMachineKey()
	kid, _ := ward.MachineKeyID(key.Public())
	entered, release := make(chan struct{}, 1), make(chan struct{})
	url, calls := tokenEndpoint(t, time.Now, key.Public(), kid, "ES256", func(n int64) (int, string) {
		if n == 1 {
			entered <- struct{}{}
			<-release
		}
		return http.StatusOK, `{"access_token":"token-` + string(rune('0'+n)) + `","expires_in":100}`
	})
	tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: url, MachineID: machineID, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan string, 1)
	go func() {
		got, _ := tokens.Token(t.Context())
		first <- got
	}()
	<-entered
	const waiters = 4
	results := make(chan string, waiters)
	for range waiters {
		go func() {
			got, err := tokens.Token(t.Context())
			if err != nil {
				t.Error(err)
			}
			results <- got
		}()
	}
	// A waiter that gives up returns its context's error.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tokens.Token(gone); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter: %v", err)
	}
	close(release)
	if got := <-first; got != "token-1" {
		t.Fatalf("first: %q", got)
	}
	for range waiters {
		if got := <-results; got != "token-1" {
			t.Fatalf("waiter: %q", got)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d token requests, want 1", n)
	}
}
