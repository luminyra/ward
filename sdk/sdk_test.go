package ward_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/api/event"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestVerifierAndIdentity(t *testing.T) {
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", ring.Handler(time.Minute))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	// An issuer may be written with a trailing slash.
	issuer := server.URL + "/"
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: "at+jwt"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(t.Context(), seal.Token{Subject: "user-1", Audience: []string{"shop"}, Extra: map[string]any{
		"sid": "session-1", "email": "ada@example.test", "email_verified": true, "preferred_username": "ada",
		"phone_number": "+15550100", "phone_number_verified": true, "device_id": "phone-1", "platform": "ios",
		"roles": []string{"admin"}, "org_id": "org-1", "org_roles": "not a list",
	}})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := ward.NewVerifier(issuer, "shop")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := verifier.Authenticate(t.Context(), "Bearer "+token)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ward.FromContext(ctx)
	if !ok || got.UserID != "user-1" || got.SessionID != "session-1" || got.Email != "ada@example.test" || !got.EmailVerified ||
		got.Username != "ada" || got.Phone != "+15550100" || !got.PhoneVerified || got.DeviceID != "phone-1" || got.Platform != "ios" ||
		len(got.Roles) != 1 || got.Roles[0] != "admin" || got.OrganizationID != "org-1" || got.OrganizationRoles != nil {
		t.Fatalf("identity: %v %+v", ok, got)
	}
	if _, ok := ward.FromContext(t.Context()); ok {
		t.Error("an unverified request has an identity")
	}
	other, err := ward.NewVerifier(issuer, "another-app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Verify(t.Context(), token); err == nil {
		t.Error("another app's token passed")
	}
}

// send posts body to h as ward would, signed with secret.
func send(t *testing.T, h http.Handler, secret hail.Secret, body string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks", strings.NewReader(body))
	at := time.Now()
	req.Header.Set("Webhook-Id", "msg_1")
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("Webhook-Signature", hail.Sign("msg_1", at, []byte(body), secret))
	answer := httptest.NewRecorder()
	h.ServeHTTP(answer, req)
	return answer.Code
}

func TestWebhook(t *testing.T) {
	secret := hail.NewSecret()
	var got []string
	fail := false
	handler, err := ward.Webhook{
		Secret: secret.Encode(),
		User: func(_ context.Context, m event.Message[event.UserData]) error {
			got = append(got, m.ID+" "+string(m.Type)+" "+m.Data.User.Email)
			if fail {
				return errors.New("the database is down")
			}
			return nil
		},
		PushTokensChanged: func(_ context.Context, m event.Message[event.PushTokensData]) error {
			got = append(got, m.ID+" "+string(m.Type)+" "+m.Data.SessionID+" "+strings.Join(m.Data.Providers, ","))
			return nil
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	created := `{"type":"user.created","data":{"user":{"email":"ada@example.test"}}}`
	for body, want := range map[string]int{
		created: http.StatusNoContent,
		// No function takes it, and a type ward may add later.
		`{"type":"session.ended","data":{}}`: http.StatusNoContent,
		`{"type":"user.merged","data":7}`:    http.StatusNoContent,
		`not json`:                           http.StatusInternalServerError,
		`{"type":"user.updated","data":7}`:   http.StatusInternalServerError,
		strings.Repeat("x", 2<<20):           http.StatusRequestEntityTooLarge,
	} {
		if status := send(t, handler, secret, body); status != want {
			t.Errorf("%.40s: %d, want %d", body, status, want)
		}
	}
	pushed := `{"type":"session.push_tokens_changed","data":{"sessionId":"s-1","providers":["apns","apns_voip"]}}`
	if status := send(t, handler, secret, pushed); status != http.StatusNoContent {
		t.Errorf("changed push tokens: %d", status)
	}
	want := []string{"msg_1 user.created ada@example.test", "msg_1 session.push_tokens_changed s-1 apns,apns_voip"}
	if !slices.Equal(got, want) {
		t.Errorf("delivered: %q", got)
	}
	fail = true
	if status := send(t, handler, secret, created); status != http.StatusInternalServerError {
		t.Errorf("a failing function: %d", status)
	}
	if status := send(t, handler, hail.NewSecret(), created); status != http.StatusUnauthorized {
		t.Errorf("another secret: %d", status)
	}
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hooks", nil))
	if answer.Code != http.StatusMethodNotAllowed || answer.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET: %d", answer.Code)
	}
	if _, err := (ward.Webhook{Secret: "short"}).Handler(); err == nil {
		t.Error("a bad secret was accepted")
	}
	// The zero Logger logs to the default.
	if _, err := (ward.Webhook{Secret: secret.Encode()}).Handler(); err != nil {
		t.Error(err)
	}
}

// users records the metadata of the calls it answers.
type users struct {
	userv1.UnimplementedUserServiceServer
	calls chan metadata.MD
}

func (u users) GetUser(ctx context.Context, r *userv1.GetUserRequest) (*userv1.User, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	u.calls <- md
	return &userv1.User{UserId: r.GetUserId()}, nil
}

func TestClient(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls := grpc.NewServer(), make(chan metadata.MD, 1)
	userv1.RegisterUserServiceServer(server, users{calls: calls})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	client, err := ward.Dial(ward.ClientConfig{Address: listener.Addr().String(), SecretKey: "sk_test", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	call := func(ctx context.Context) metadata.MD {
		t.Helper()
		if _, err := client.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: "u"}); err != nil {
			t.Fatal(err)
		}
		return <-calls
	}
	for name, c := range map[string]struct {
		ctx               context.Context
		authorization, ip string
		userAgent         string
	}{
		"the backend":   {t.Context(), "Bearer sk_test", "", ""},
		"for a user":    {ward.ForEndUser(t.Context(), "203.0.113.7", "browser"), "Bearer sk_test", "203.0.113.7", "browser"},
		"nothing known": {ward.ForEndUser(t.Context(), "", ""), "Bearer sk_test", "", ""},
		"as a user":     {ward.AsUser(t.Context(), "token"), "Bearer token", "", ""},
	} {
		md := call(c.ctx)
		first := func(key string) string {
			if v := md.Get(key); len(v) == 1 {
				return v[0]
			}
			return strings.Join(md.Get(key), "|")
		}
		if first("authorization") != c.authorization || first("x-ward-client-ip") != c.ip || first("x-ward-client-user-agent") != c.userAgent {
			t.Errorf("%s: %v", name, md)
		}
	}

	for name, cfg := range map[string]ward.ClientConfig{
		"no address":  {SecretKey: "sk_test"},
		"not a key":   {Address: "ward:9090", SecretKey: "password"},
		"bad address": {Address: "unknown-scheme:///\x7f", SecretKey: "sk_test"},
	} {
		if _, err := ward.Dial(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Without Insecure the connection is TLS.
	secure, err := ward.Dial(ward.ClientConfig{Address: listener.Addr().String(), SecretKey: "sk_test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secure.Close() })
	if _, err := secure.Users.GetUser(t.Context(), &userv1.GetUserRequest{}); err == nil {
		t.Error("TLS to a plaintext server succeeded")
	}
}
