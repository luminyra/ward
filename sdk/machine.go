package ward

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/seal"
)

// assertionType is the client_assertion_type of RFC 7523.
const assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

// MachineConfig says how a machine, such as an AI agent running on a laptop
// or in a sandbox, gets access tokens of its own from ward: by signing a
// short assertion with its private key, which ward's token endpoint trades
// for an access token of the machine's app. Key is set in code.
type MachineConfig struct {
	// Issuer is ward's public URL, as its issuer setting says. Ward takes an
	// assertion only if it names this URL, whichever address it arrives at.
	Issuer string `toml:"issuer" json:"issuer" env:"ISSUER" required:"true" usage:"ward's public URL"`
	// TokenURL is where the token requests go. Empty selects
	// <Issuer>/oauth2/token; set it to reach ward at another address, such as
	// inside the cluster.
	TokenURL string `toml:"token_url" json:"token_url" env:"TOKEN_URL" usage:"ward's token endpoint; default <issuer>/oauth2/token"`
	// MachineID is the machine's ID, machine_ and a UUID.
	MachineID string `toml:"machine_id" json:"machine_id" env:"MACHINE_ID" required:"true" usage:"the machine's ID, machine_..."`
	// Scopes are those asked for; empty asks for all the machine has.
	Scopes []string `toml:"scopes" json:"scopes" env:"SCOPES" usage:"scopes to ask for; empty for all"`
	// Key is the private key whose public half ward has, by AddMachineKey or
	// EnrollMachine: a P-256, Ed25519 or RSA key.
	Key crypto.Signer `toml:"-" json:"-"`
	// Client makes the token requests. Nil selects a client with a
	// ten-second timeout.
	Client *http.Client `toml:"-" json:"-"`
	// Now supplies the time. Nil uses time.Now.
	Now func() time.Time `toml:"-" json:"-"`
}

// MachineTokens supplies a machine's access tokens, signing a new assertion
// for a new token when the one it has has a fifth of its lifetime left. It
// implements seal.TokenSource, so that a trans or HTTP client sends its
// tokens, and is safe for concurrent use: a renewal does not hold up the
// callers while the token in hand has not expired.
type MachineTokens struct {
	cfg    MachineConfig
	signer *seal.Signer
	// audience names ward's token endpoint in the assertions, by the issuer,
	// and tokenURL is where to reach it.
	audience, tokenURL string

	mu        sync.Mutex
	token     string
	renewAt   time.Time
	expiresAt time.Time
	// retryAt holds off another request after a failed renewal while the
	// token in hand still serves.
	retryAt time.Time
	// flight is the token request under way, if any.
	flight *tokenFlight
}

// tokenFlight is a token request that callers without a usable token wait
// for.
type tokenFlight struct {
	done chan struct{}
	err  error
}

// renewRetry is how long MachineTokens waits after a failed renewal before
// asking ward again, while its token has not expired.
const renewRetry = 5 * time.Second

// NewMachineTokens returns the token source of the machine cfg names. It
// asks ward for nothing until the first Token.
func NewMachineTokens(cfg MachineConfig) (*MachineTokens, error) {
	if cfg.Issuer == "" || !IsMachineID(cfg.MachineID) || cfg.Key == nil {
		return nil, errors.New("ward: Issuer, a machine_ MachineID and Key are required")
	}
	alg, err := keyAlgorithm(cfg.Key.Public())
	if err != nil {
		return nil, err
	}
	kid, err := MachineKeyID(cfg.Key.Public())
	if err != nil {
		return nil, err
	}
	ring, err := seal.NewKeyRing(seal.SigningKey{ID: kid, Algorithm: alg, Signer: cfg.Key})
	if err != nil {
		return nil, fmt.Errorf("ward: %w", err)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	audience := strings.TrimSuffix(cfg.Issuer, "/") + "/oauth2/token"
	tokenURL := cfg.TokenURL
	if tokenURL == "" {
		tokenURL = audience
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: cfg.MachineID, Keys: ring, TTL: time.Minute, Now: cfg.Now})
	if err != nil {
		return nil, fmt.Errorf("ward: %w", err)
	}
	return &MachineTokens{cfg: cfg, signer: signer, audience: audience, tokenURL: tokenURL}, nil
}

// KeyID returns the ID ward knows the machine's key by, its RFC 7638 JWK
// thumbprint.
func (m *MachineTokens) KeyID() string {
	id, _ := MachineKeyID(m.cfg.Key.Public())
	return id
}

// Token returns an access token of the machine that is good for a while
// yet, getting a new one when needed. An error from ward's token endpoint
// says its OAuth error, such as invalid_client for a disabled machine or a
// removed key.
//
// Once a token has a fifth of its lifetime left, one caller asks ward for
// the next while the others keep the token in hand; when that fails, the
// token serves until it expires and ward is asked again at most every five
// seconds. Only callers without an unexpired token wait for ward, and they
// share one request.
func (m *MachineTokens) Token(ctx context.Context) (string, error) {
	for {
		m.mu.Lock()
		now := m.cfg.Now()
		valid := m.token != "" && now.Before(m.expiresAt)
		if valid && (now.Before(m.renewAt) || m.flight != nil || now.Before(m.retryAt)) {
			token := m.token
			m.mu.Unlock()
			return token, nil
		}
		if f := m.flight; f != nil {
			m.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			// A request that its own caller gave up on says nothing of ward.
			if f.err != nil && !errors.Is(f.err, context.Canceled) && !errors.Is(f.err, context.DeadlineExceeded) {
				return "", f.err
			}
			continue
		}
		f := &tokenFlight{done: make(chan struct{})}
		m.flight = f
		m.mu.Unlock()
		return m.renew(ctx, f, now)
	}
}

// renew asks ward for a token as f, which began at now.
func (m *MachineTokens) renew(ctx context.Context, f *tokenFlight, now time.Time) (string, error) {
	token, ttl, err := m.fetch(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flight, f.err = nil, err
	close(f.done)
	if err != nil {
		if ctx.Err() == nil {
			m.retryAt = m.cfg.Now().Add(renewRetry)
		}
		// A token that has not expired still serves while ward cannot be had.
		if m.token != "" && m.cfg.Now().Before(m.expiresAt) {
			return m.token, nil
		}
		return "", err
	}
	m.token, m.renewAt, m.expiresAt, m.retryAt = token, now.Add(ttl*4/5), now.Add(ttl), time.Time{}
	return token, nil
}

// TokenError is an error answered by ward's token endpoint.
type TokenError struct {
	Status      int
	Code        string
	Description string
}

func (e *TokenError) Error() string {
	return fmt.Sprintf("ward: token endpoint answered %d %s: %s", e.Status, e.Code, e.Description)
}

func (m *MachineTokens) fetch(ctx context.Context) (string, time.Duration, error) {
	assertion, err := m.signer.Sign(ctx, seal.Token{Subject: m.cfg.MachineID, Audience: []string{m.audience}})
	if err != nil {
		return "", 0, fmt.Errorf("ward: sign the assertion: %w", err)
	}
	form := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {m.cfg.MachineID},
		"client_assertion_type": {assertionType}, "client_assertion": {assertion},
	}
	if len(m.cfg.Scopes) > 0 {
		form.Set("scope", strings.Join(m.cfg.Scopes, " "))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.cfg.Client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("ward: token request: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil && resp.StatusCode == http.StatusOK {
		return "", 0, fmt.Errorf("ward: token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" || body.ExpiresIn <= 0 {
		return "", 0, &TokenError{Status: resp.StatusCode, Code: body.Error, Description: body.Description}
	}
	return body.AccessToken, time.Duration(body.ExpiresIn) * time.Second, nil
}

// GenerateMachineKey makes a P-256 key for a machine, and returns it with
// its public half as a PEM PUBLIC KEY, which AddMachineKey and
// EnrollMachine take. Keep the private key where only the machine reads it;
// MarshalMachineKey writes it as PEM.
func GenerateMachineKey() (crypto.Signer, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	public, err := PublicKeyPEM(key.Public())
	return key, public, err
}

// PublicKeyPEM writes a public key as a PEM PUBLIC KEY block.
func PublicKeyPEM(public crypto.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return "", fmt.Errorf("ward: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// MarshalMachineKey writes a private key as a PEM PKCS #8 block, and
// ParseMachineKey reads it back.
func MarshalMachineKey(key crypto.Signer) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("ward: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParseMachineKey reads a PEM PKCS #8 private key of a machine.
func ParseMachineKey(data []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("ward: not a PEM PRIVATE KEY")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("ward: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("ward: not a signing key")
	}
	if _, err := keyAlgorithm(signer.Public()); err != nil {
		return nil, err
	}
	return signer, nil
}

// MachineKeyID returns the ID that ward gives a machine's public key: its
// RFC 7638 JWK thumbprint, in unpadded base64url.
func MachineKeyID(public crypto.PublicKey) (string, error) {
	if _, err := keyAlgorithm(public); err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	// The members in the order RFC 7638 requires.
	var members struct {
		Crv string `json:"crv,omitempty"`
		E   string `json:"e,omitempty"`
		KTY string `json:"kty"`
		N   string `json:"n,omitempty"`
		X   string `json:"x,omitempty"`
		Y   string `json:"y,omitempty"`
	}
	switch k := public.(type) {
	case *ecdsa.PublicKey:
		point, err := k.Bytes()
		if err != nil {
			return "", fmt.Errorf("ward: %w", err)
		}
		members.Crv, members.KTY, members.X, members.Y = "P-256", "EC", encode(point[1:33]), encode(point[33:])
	case ed25519.PublicKey:
		members.Crv, members.KTY, members.X = "Ed25519", "OKP", encode(k)
	case *rsa.PublicKey:
		members.E, members.KTY, members.N = encode(big.NewInt(int64(k.E)).Bytes()), "RSA", encode(k.N.Bytes())
	}
	data, _ := json.Marshal(members)
	sum := sha256.Sum256(data)
	return encode(sum[:]), nil
}

// keyAlgorithm returns the JWS algorithm of a machine's key.
func keyAlgorithm(public crypto.PublicKey) (string, error) {
	switch k := public.(type) {
	case *ecdsa.PublicKey:
		if k.Curve == elliptic.P256() {
			return "ES256", nil
		}
	case ed25519.PublicKey:
		return "EdDSA", nil
	case *rsa.PublicKey:
		if bits := k.N.BitLen(); bits >= 2048 && bits <= 4096 {
			return "RS256", nil
		}
	}
	return "", errors.New("ward: a machine's key is P-256, Ed25519 or RSA of 2048 to 4096 bits")
}

// Enrolled is a machine that registered its key with an enrollment code.
type Enrolled struct {
	MachineID string
	KeyID     string
}

// EnrollMachine registers the public half of key with an enrollment code
// that the app's backend made, at ward's HTTP API at base, such as
// https://auth.example.com, and returns the machine's ID, which
// MachineConfig takes. name says where the key is, such as the host name.
// A freshly installed connector calls it once, then keeps its key and ID.
func EnrollMachine(ctx context.Context, client *http.Client, base, code string, key crypto.Signer, name string) (Enrolled, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	public, err := PublicKeyPEM(key.Public())
	if err != nil {
		return Enrolled{}, err
	}
	payload, _ := json.Marshal(map[string]string{"code": code, "publicKey": public, "name": name})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+"/v1/machines:enroll", bytes.NewReader(payload))
	if err != nil {
		return Enrolled{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Enrolled{}, fmt.Errorf("ward: enroll: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Machine struct {
			MachineID string `json:"machineId"`
		} `json:"machine"`
		KeyID  string `json:"keyId"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	if resp.StatusCode != http.StatusOK || body.Machine.MachineID == "" {
		return Enrolled{}, fmt.Errorf("ward: enroll answered %d %s: %s", resp.StatusCode, body.Code, body.Detail)
	}
	return Enrolled{MachineID: body.Machine.MachineID, KeyID: body.KeyID}, nil
}
