package ward_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/disc"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans/rpc"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// issuer serves a key set at /.well-known/jwks.json and returns ward's
// issuer URL, written with a trailing slash, and signers of access tokens and
// of tokens of another type.
func issuer(t *testing.T) (string, *seal.Signer, *seal.Signer) {
	t.Helper()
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
	url := server.URL + "/"
	access, err := seal.NewSigner(seal.SignerConfig{Issuer: url, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	other, err := seal.NewSigner(seal.SignerConfig{Issuer: url, Keys: ring, Type: "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	return url, access, other
}

func sign(t *testing.T, s *seal.Signer, app string, extra map[string]any) string {
	t.Helper()
	token, err := s.Sign(t.Context(), seal.Token{Subject: "user-1", Audience: []string{app}, Scopes: []string{"orders.read"}, Extra: extra})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestVerifierAndIdentity(t *testing.T) {
	url, access, other := issuer(t)
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: url, Apps: []string{"shop", "blog"}})
	if err != nil {
		t.Fatal(err)
	}
	token := sign(t, access, "shop", map[string]any{
		"sid": "session-1", "email": "ada@example.test", "email_verified": true, "preferred_username": "ada",
		"phone_number": "+15550100", "phone_number_verified": true, "device_id": "phone-1", "platform": "ios",
		"roles": []string{"admin"}, "org_id": "org-1", "org_roles": "owner billing",
	})
	ctx, err := verifier.Authenticate(t.Context(), "Bearer "+token)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ward.FromContext(ctx)
	want := ward.Identity{
		AppID: "shop", Issuer: url, UserID: "user-1", SessionID: "session-1",
		Email: "ada@example.test", EmailVerified: true, Username: "ada", Phone: "+15550100", PhoneVerified: true,
		DeviceID: "phone-1", Platform: "ios", Roles: []string{"admin"}, OrganizationID: "org-1",
		OrganizationRoles: []string{"owner", "billing"}, Scopes: []string{"orders.read"}, AuthMethod: "jwt",
	}
	if !ok || !equal(got, want) {
		t.Fatalf("identity: %v\n%+v\nwant\n%+v", ok, got, want)
	}
	// The other app of the verifier, and a session without a device, which
	// is a device of its own.
	id, err := verifier.Verify(t.Context(), sign(t, access, "blog", map[string]any{"sid": "s-2"}))
	if err != nil || id.AppID != "blog" || id.DeviceID != "s-2" {
		t.Errorf("blog: %+v %v", id, err)
	}
	for name, bad := range map[string]string{
		"another app":      sign(t, access, "another", nil),
		"an ID token":      sign(t, other, "shop", nil),
		"a mistyped claim": sign(t, access, "shop", map[string]any{"email_verified": "yes"}),
		"a mistyped sid":   sign(t, access, "shop", map[string]any{"sid": 7}),
		"not a token":      "x",
	} {
		if _, err := verifier.Verify(t.Context(), bad); !errors.Is(err, seal.ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := verifier.Authenticate(t.Context(), "Bearer "+bad); err == nil {
			t.Errorf("%s: authenticated", name)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+bad)
		if _, err := verifier.AuthenticateRequest(req); err == nil {
			t.Errorf("%s: request authenticated", name)
		}
	}
	if _, ok := ward.FromContext(t.Context()); ok {
		t.Error("an unverified request has an identity")
	}

	// HTTP.
	echo := verifier.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := ward.FromContext(r.Context())
		_, _ = io.WriteString(w, id.AppID+" "+id.UserID+" "+id.Email)
	}))
	for header, want := range map[string]string{
		"Bearer " + token: "200 shop user-1 ada@example.test",
		"":                "401 ",
		"Bearer " + sign(t, access, "shop", map[string]any{"roles": 7}): "401 ",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		echo.ServeHTTP(rec, req)
		got := strconv.Itoa(rec.Code) + " "
		if rec.Code == http.StatusOK {
			got += rec.Body.String()
		}
		if got != want {
			t.Errorf("HTTP %.20s: %q, want %q", header, got, want)
		}
	}

	for name, cfg := range map[string]ward.VerifierConfig{
		"no apps":        {Issuer: url},
		"relative keys":  {Issuer: url, Apps: []string{"shop"}, JWKSURL: "/.well-known/jwks.json"},
		"keys scheme":    {Issuer: url, Apps: []string{"shop"}, JWKSURL: "ftp://ward/keys"},
		"keys url":       {Issuer: url, Apps: []string{"shop"}, JWKSURL: "http://[::1"},
		"no issuer":      {Apps: []string{"shop"}},
		"not base64":     {Issuer: url, Apps: []string{"shop"}, GatewaySecrets: []string{"!!"}},
		"a short secret": {Issuer: url, Apps: []string{"shop"}, GatewaySecrets: []string{"c2hvcnQ"}},
	} {
		if _, err := ward.NewVerifier(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestJWKSURL fetches ward's keys at another address than its public URL,
// as inside a cluster.
func TestJWKSURL(t *testing.T) {
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /internal/keys", ring.Handler(time.Minute))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	const public = "https://auth.example.invalid"
	access, err := seal.NewSigner(seal.SignerConfig{Issuer: public, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	token := sign(t, access, "shop", nil)

	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: public, Apps: []string{"shop"}, JWKSURL: server.URL + "/internal/keys"})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := verifier.Verify(t.Context(), token); err != nil || id.UserID != "user-1" || id.Issuer != public {
		t.Errorf("Verify = %+v, %v", id, err)
	}
	// Without it, the keys are looked for under the issuer.
	var asked []string
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		return nil, errors.New("unreachable")
	})}
	verifier, err = ward.NewVerifier(ward.VerifierConfig{Issuer: public + "/", Apps: []string{"shop"}, JWKS: seal.JWKSConfig{Client: client}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), token); !errors.Is(err, seal.ErrKeysUnavailable) || len(asked) == 0 || asked[0] != public+"/.well-known/jwks.json" {
		t.Errorf("default keys URL: %v, asked %v", err, asked)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func equal(a, b ward.Identity) bool {
	return a.AppID == b.AppID && a.Issuer == b.Issuer && a.UserID == b.UserID && a.SessionID == b.SessionID &&
		a.Email == b.Email && a.EmailVerified == b.EmailVerified && a.Username == b.Username &&
		a.Phone == b.Phone && a.PhoneVerified == b.PhoneVerified && a.DeviceID == b.DeviceID && a.Platform == b.Platform &&
		slices.Equal(a.Roles, b.Roles) && a.OrganizationID == b.OrganizationID && slices.Equal(a.OrganizationRoles, b.OrganizationRoles) &&
		slices.Equal(a.Scopes, b.Scopes) && a.AuthMethod == b.AuthMethod && a.ClientIP == b.ClientIP
}

func TestGateway(t *testing.T) {
	url, access, _ := issuer(t)
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	encoded := base64.RawURLEncoding.EncodeToString(secret)
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: url, Apps: []string{"shop"}, GatewaySecrets: []string{encoded}})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	// A gateway verifies the token and signs what it found.
	id, err := verifier.Verify(t.Context(), sign(t, access, "shop", map[string]any{"sid": "s-1", "roles": []string{"editor"}}))
	if err != nil {
		t.Fatal(err)
	}
	id.ClientIP = "203.0.113.7"
	id.AuthMethod = "jwt"
	header := http.Header{}
	if err := signer.Write(pass.HeaderCarrier(header), id.Pass()); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header = header.Clone()
	ctx, err := verifier.AuthenticateRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := ward.FromContext(ctx)
	if got.UserID != "user-1" || got.AppID != "shop" || got.DeviceID != "s-1" || got.ClientIP != "203.0.113.7" || !got.HasRole("editor") {
		t.Errorf("gateway identity: %+v", got)
	}
	if err := ward.Authorize(ctx, "role:editor"); err != nil {
		t.Errorf("authorize behind a gateway: %v", err)
	}
	// The same headers in a dove message.
	headers := map[string]string{}
	if err := signer.Write(pass.MapCarrier(headers), id.Pass()); err != nil {
		t.Fatal(err)
	}
	if got, err := verifier.ReadIdentity(pass.MapCarrier(headers)); err != nil || got.SessionID != "s-1" {
		t.Errorf("ReadIdentity: %+v %v", got, err)
	}
	// A pass identity in a context of another middleware.
	if got, ok := ward.FromContext(pass.WithIdentity(t.Context(), id.Pass())); !ok || got.UserID != "user-1" {
		t.Errorf("pass context: %+v", got)
	}

	other := id
	other.AppID = "another"
	forged := map[string]string{}
	_ = signer.Write(pass.MapCarrier(forged), other.Pass())
	nobody := id
	nobody.UserID = ""
	anonymous := map[string]string{}
	_ = signer.Write(pass.MapCarrier(anonymous), nobody.Pass())
	for name, h := range map[string]map[string]string{
		"another app": forged, "no subject": anonymous, "unsigned": {pass.HeaderSubject: "user-1"},
	} {
		if _, err := verifier.ReadIdentity(pass.MapCarrier(h)); !errors.Is(err, seal.ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	tokensOnly, err := ward.NewVerifier(ward.VerifierConfig{Issuer: url, Apps: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tokensOnly.ReadIdentity(pass.MapCarrier(headers)); err == nil {
		t.Error("a verifier without gateway secrets read headers")
	}
	// Without gateway secrets, the headers are no credentials.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header = header.Clone()
	if _, err := tokensOnly.AuthenticateRequest(req); err == nil {
		t.Error("headers passed a verifier of tokens")
	}
	req.Header.Set(pass.HeaderSignature, "t=1,v1=AA")
	if _, err := verifier.AuthenticateRequest(req); err == nil {
		t.Error("a bad signature passed")
	}
}

func TestIdentityOf(t *testing.T) {
	if _, err := ward.IdentityOf(nil); err == nil {
		t.Error("no claims mapped")
	}
	claims := &seal.Claims{Subject: "u", Raw: map[string]json.RawMessage{"email": json.RawMessage(`null`)}}
	if id, err := ward.IdentityOf(claims); err != nil || id.Email != "" {
		t.Errorf("a null claim: %+v %v", id, err)
	}
	// Claims that do not map leave no identity.
	bad := seal.WithClaims(t.Context(), &seal.Claims{Subject: "u", Raw: map[string]json.RawMessage{"roles": json.RawMessage(`7`)}})
	if _, ok := ward.FromContext(bad); ok {
		t.Error("bad claims made an identity")
	}
}

// post sends body to h as ward would, signed with secrets.
func post(t *testing.T, h http.Handler, body string, secrets ...hail.Secret) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks", strings.NewReader(body))
	at := time.Now()
	req.Header.Set("Webhook-Id", "msg_1")
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("Webhook-Signature", hail.Sign("msg_1", at, []byte(body), secrets...))
	answer := httptest.NewRecorder()
	h.ServeHTTP(answer, req)
	return answer.Code
}

func TestWebhook(t *testing.T) {
	shared, old, shop, blog := hail.NewSecret(), hail.NewSecret(), hail.NewSecret(), hail.NewSecret()
	var got []string
	var logs bytes.Buffer
	fail := false
	handler, err := ward.Webhook{
		User: func(_ context.Context, m event.Message[event.UserData]) error {
			got = append(got, m.ID+" "+string(m.Type)+" "+m.Data.AppID+" "+m.Data.User.Email)
			if fail {
				return errors.New("the database is down")
			}
			return nil
		},
		PushTokensChanged: func(_ context.Context, m event.Message[event.PushTokensData]) error {
			got = append(got, m.ID+" "+string(m.Type)+" "+m.Data.SessionID+" "+strings.Join(m.Data.Providers, ","))
			return nil
		},
		ReportCreated: func(_ context.Context, m event.Message[event.ReportData]) error {
			got = append(got, string(m.Type)+" "+m.Data.CaseID+" "+m.Data.ReporterID)
			return nil
		},
		ReportSettled: func(_ context.Context, m event.Message[event.ReportSettledData]) error {
			got = append(got, string(m.Type)+" "+m.Data.CaseID+" "+string(m.Data.Resolution))
			return nil
		},
		Secrets:    []string{shared.Encode(), old.Encode()},
		AppSecrets: map[string][]string{"shop": {shop.Encode()}, "blog": {blog.Encode()}},
		Logger:     slog.New(slog.NewTextHandler(&logs, nil)),
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	created := `{"type":"user.created","data":{"appId":"shop","user":{"email":"ada@example.test"}}}`
	for name, c := range map[string]struct {
		body    string
		secrets []hail.Secret
		want    int
	}{
		"shared":                  {created, []hail.Secret{shared}, http.StatusNoContent},
		"the old shared":          {created, []hail.Secret{old}, http.StatusNoContent},
		"the app's":               {created, []hail.Secret{shop}, http.StatusNoContent},
		"another app's":           {created, []hail.Secret{blog}, http.StatusUnauthorized},
		"unknown":                 {created, []hail.Secret{hail.NewSecret()}, http.StatusUnauthorized},
		"an app is deleted":       {`{"type":"app.deleted","data":{"appId":"shop"}}`, []hail.Secret{shared}, http.StatusNoContent},
		"an app deletes itself":   {`{"type":"app.deleted","data":{"appId":"shop"}}`, []hail.Secret{shop}, http.StatusUnauthorized},
		"no function takes it":    {`{"type":"session.ended","data":{}}`, []hail.Secret{shared}, http.StatusNoContent},
		"a type ward adds later":  {`{"type":"user.merged","data":7}`, []hail.Secret{shared}, http.StatusNoContent},
		"not json":                {`not json`, []hail.Secret{shared}, http.StatusNoContent},
		"data of the wrong shape": {`{"type":"user.updated","data":7}`, []hail.Secret{shared}, http.StatusNoContent},
		"too large":               {strings.Repeat("x", 2<<20), []hail.Secret{shared}, http.StatusRequestEntityTooLarge},
	} {
		got = nil
		if status := post(t, handler, c.body, c.secrets...); status != c.want {
			t.Errorf("%s: %d, want %d", name, status, c.want)
		}
	}
	// What no retry would mend is logged and not asked for again.
	if out := logs.String(); strings.Count(out, "level=ERROR") != 2 || strings.Count(out, "source=ward id=msg_1") != 2 {
		t.Errorf("dropped events in the log:\n%s", out)
	}
	got = nil
	pushed := `{"type":"session.push_tokens_changed","data":{"appId":"blog","sessionId":"s-1","providers":["apns","apns_voip"]}}`
	if status := post(t, handler, pushed, blog); status != http.StatusNoContent {
		t.Errorf("changed push tokens: %d", status)
	}
	if status := post(t, handler, created, shared); status != http.StatusNoContent {
		t.Error(status)
	}
	for _, body := range []string{
		`{"type":"report.created","data":{"appId":"shop","caseId":"c-1","reporterId":"bo"}}`,
		`{"type":"report.settled","data":{"appId":"shop","caseId":"c-1","resolution":"dismissed"}}`,
	} {
		if status := post(t, handler, body, shop); status != http.StatusNoContent {
			t.Errorf("a report: %d", status)
		}
	}
	want := []string{
		"msg_1 session.push_tokens_changed s-1 apns,apns_voip", "msg_1 user.created shop ada@example.test",
		"report.created c-1 bo", "report.settled c-1 dismissed",
	}
	if !slices.Equal(got, want) {
		t.Errorf("delivered: %q", got)
	}
	fail = true
	if status := post(t, handler, created, shared); status != http.StatusInternalServerError {
		t.Errorf("a failing function: %d", status)
	}
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hooks", nil))
	if answer.Code != http.StatusMethodNotAllowed || answer.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET: %d", answer.Code)
	}

	// Secrets of one app alone.
	only, err := ward.Webhook{AppSecrets: map[string][]string{"shop": {shop.Encode()}}}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	if status := post(t, only, created, shop); status != http.StatusNoContent {
		t.Errorf("one app: %d", status)
	}
	if status := post(t, only, `{"type":"user.created","data":{"appId":"blog"}}`, shop); status != http.StatusUnauthorized {
		t.Errorf("an app without secrets: %d", status)
	}
	for name, w := range map[string]ward.Webhook{
		"no secret":         {},
		"a bad secret":      {Secrets: []string{"short"}},
		"a bad app secret":  {AppSecrets: map[string][]string{"shop": {"short"}}},
		"apps with nothing": {AppSecrets: map[string][]string{"shop": nil}},
	} {
		if _, err := w.Handler(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDove(t *testing.T) {
	broker := dove.NewMemory()
	src, err := broker.Subscribe(event.Subject("", "shop", event.SessionEnded), "lark")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan event.Message[event.SessionData], 1)
	consumer := ward.NewConsumer(src, ward.Events{
		SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error {
			ended <- m
			return nil
		},
	}, dove.ConsumerConfig{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := consumer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Close() })
	body := `{"type":"session.ended","data":{"appId":"shop","userId":"u","sessionId":"s","reason":"logout"}}`
	if err := broker.Publish(t.Context(), dove.Message{ID: "evt_1", Topic: event.Subject("", "shop", event.SessionEnded), Key: "u", Payload: []byte(body)}); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-ended:
		if m.ID != "evt_1" || m.Data.Reason != event.ReasonLogout || m.Data.AppID != "shop" {
			t.Errorf("message: %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}

	h := ward.Events{}.Dove()
	if err := h(t.Context(), dove.Message{Payload: []byte(`{"type":"user.created","data":[]}`)}); err != nil {
		t.Errorf("an event without a function: %v", err)
	}
	// A body that is not an event is never delivered again; a function's
	// error is.
	busy := errors.New("busy")
	h = ward.Events{User: func(context.Context, event.Message[event.UserData]) error { return busy }}.Dove()
	for _, body := range []string{`nope`, `{"type":5}`, `{"type":"user.created","data":[]}`, `{"type":"user.created","data":{"user":{"userId":1}}}`} {
		if err := h(t.Context(), dove.Message{Payload: []byte(body)}); !resil.IsStop(err) {
			t.Errorf("%s: %v is not permanent", body, err)
		}
	}
	if err := h(t.Context(), dove.Message{Payload: []byte(`{"type":"user.created","data":{}}`)}); !errors.Is(err, busy) || resil.IsStop(err) {
		t.Errorf("the function's error: %v", err)
	}
	if ward.Subjects("", "") != "ward.events.>" || ward.Subjects("acme.ward", "app") != "acme.ward.app.>" {
		t.Error("Subjects")
	}
}

// users answers the calls of a user service and records their metadata.
type users struct {
	userv1.UnimplementedUserServiceServer
	calls chan metadata.MD
}

func (u users) record(ctx context.Context) {
	md, _ := metadata.FromIncomingContext(ctx)
	u.calls <- md
}

func (u users) GetUser(ctx context.Context, r *userv1.GetUserRequest) (*userv1.User, error) {
	u.record(ctx)
	return &userv1.User{UserId: r.GetUserId()}, nil
}

func (users) Register(_ context.Context, r *userv1.RegisterRequest) (*userv1.RegisterResponse, error) {
	if r.GetInviteCode() != "invite" {
		return nil, status.Error(codes.InvalidArgument, "wrong invitation")
	}
	return &userv1.RegisterResponse{}, nil
}

type sessions struct {
	sessionv1.UnimplementedSessionServiceServer
}

func (sessions) SignInWithCode(_ context.Context, r *sessionv1.SignInWithCodeRequest) (*sessionv1.Tokens, error) {
	if r.GetInviteCode() != "invite" || r.GetCode() != "123456" {
		return nil, status.Error(codes.InvalidArgument, "wrong invitation or one-time code")
	}
	return &sessionv1.Tokens{}, nil
}

func (u users) ListPushTargets(ctx context.Context, r *userv1.ListPushTargetsRequest) (*userv1.ListPushTargetsResponse, error) {
	u.record(ctx)
	switch r.GetUserId() {
	case "gone":
		return nil, status.Error(codes.NotFound, "no such user")
	case "broken":
		return nil, status.Error(codes.Unavailable, "down")
	}
	return &userv1.ListPushTargetsResponse{PushTargets: []*userv1.PushTarget{
		{SessionId: "s-1", Provider: "apns", Token: "t-1", Environment: "sandbox",
			Device:     &sessionv1.Device{DeviceId: "d-1", Platform: "ios", Name: "phone", Model: "iPhone16,2", AppVersion: "1.0"},
			UpdateTime: timestamppb.New(time.Unix(1700000000, 0))},
		{SessionId: "s-2", Provider: "fcm", Token: "t-2"},
	}}, nil
}

func (u users) ListUserIdentities(ctx context.Context, r *userv1.ListUserIdentitiesRequest) (*userv1.ListUserIdentitiesResponse, error) {
	u.record(ctx)
	switch r.GetUserId() {
	case "gone":
		return nil, status.Error(codes.NotFound, "no such user")
	case "broken":
		return nil, status.Error(codes.Unavailable, "down")
	}
	return &userv1.ListUserIdentitiesResponse{Identities: []*userv1.UserIdentity{
		{Provider: "google", Subject: "g"},
		{Provider: "wechat", UnionId: "u", OpenIds: map[string]string{"wxmp": "o-mp"}},
	}}, nil
}

func (u users) UnregisterPushToken(ctx context.Context, r *userv1.UnregisterPushTokenRequest) (*userv1.UnregisterPushTokenResponse, error) {
	u.record(ctx)
	if r.GetToken() == "" {
		return nil, status.Error(codes.InvalidArgument, "no token")
	}
	return &userv1.UnregisterPushTokenResponse{}, nil
}

func TestClient(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls := grpc.NewServer(), make(chan metadata.MD, 1)
	userv1.RegisterUserServiceServer(server, users{calls: calls})
	sessionv1.RegisterSessionServiceServer(server, sessions{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	client, err := ward.Dial(ward.ClientConfig{
		Address: listener.Addr().String(), Insecure: true,
		SecretKeys: map[string]string{"shop": "sk_shop", "blog": "sk_blog"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	shop, err := client.App("shop")
	if err != nil || shop.ID != "shop" {
		t.Fatal(shop, err)
	}
	if _, err := client.App("other"); !errors.Is(err, ward.ErrUnknownApp) {
		t.Errorf("an unknown app: %v", err)
	}
	t.Run("invitation", func(t *testing.T) {
		if _, err := shop.Users.Register(t.Context(), &userv1.RegisterRequest{InviteCode: "invite"}); err != nil {
			t.Fatal(err)
		}
		if _, err := shop.Sessions.SignInWithCode(t.Context(), &sessionv1.SignInWithCodeRequest{Code: "123456", InviteCode: "invite"}); err != nil {
			t.Fatal(err)
		}
	})
	first := func(md metadata.MD, key string) string { return strings.Join(md.Get(key), "|") }
	for name, c := range map[string]struct {
		app               string
		ctx               context.Context
		authorization, ip string
		userAgent         string
	}{
		"the backend":   {"shop", t.Context(), "Bearer sk_shop", "", ""},
		"another app":   {"blog", t.Context(), "Bearer sk_blog", "", ""},
		"for a user":    {"shop", ward.ForEndUser(t.Context(), "203.0.113.7", "browser"), "Bearer sk_shop", "203.0.113.7", "browser"},
		"for another":   {"shop", ward.ForEndUser(ward.ForEndUser(t.Context(), "203.0.113.7", "browser"), "203.0.113.8", "phone"), "Bearer sk_shop", "203.0.113.8", "phone"},
		"in two steps":  {"shop", ward.ForEndUser(ward.ForEndUser(t.Context(), "203.0.113.7", ""), "", "browser"), "Bearer sk_shop", "203.0.113.7", "browser"},
		"nothing known": {"shop", ward.ForEndUser(t.Context(), "", ""), "Bearer sk_shop", "", ""},
		"as a user":     {"blog", ward.AsUser(t.Context(), "token"), "Bearer token", "", ""},
		"as another":    {"blog", ward.AsUser(ward.AsUser(t.Context(), "token"), "other"), "Bearer other", "", ""},
	} {
		app, _ := client.App(c.app)
		if _, err := app.Users.GetUser(c.ctx, &userv1.GetUserRequest{UserId: "u"}); err != nil {
			t.Fatal(err)
		}
		md := <-calls
		if first(md, "authorization") != c.authorization || first(md, "x-ward-client-ip") != c.ip || first(md, "x-ward-client-user-agent") != c.userAgent {
			t.Errorf("%s: %v", name, md)
		}
	}

	targets, err := client.PushTargets(t.Context(), "blog", "u")
	if err != nil {
		t.Fatal(err)
	}
	if md := <-calls; first(md, "authorization") != "Bearer sk_blog" {
		t.Errorf("push targets as %v", md)
	}
	want := []ward.PushTarget{
		{SessionID: "s-1", Provider: "apns", Token: "t-1", Environment: "sandbox",
			Device:     event.Device{DeviceID: "d-1", Platform: "ios", Name: "phone", Model: "iPhone16,2", AppVersion: "1.0"},
			UpdateTime: time.Unix(1700000000, 0).UTC()},
		{SessionID: "s-2", Provider: "fcm", Token: "t-2"},
	}
	if !slices.EqualFunc(targets, want, func(a, b ward.PushTarget) bool {
		return a.SessionID == b.SessionID && a.Provider == b.Provider && a.Token == b.Token && a.Environment == b.Environment &&
			a.Device == b.Device && a.UpdateTime.Equal(b.UpdateTime)
	}) {
		t.Errorf("targets: %+v", targets)
	}
	if targets, err := client.PushTargets(t.Context(), "shop", "gone"); err != nil || targets != nil {
		t.Errorf("a user gone: %v %v", targets, err)
	}
	<-calls
	if _, err := client.PushTargets(t.Context(), "shop", "broken"); status.Code(err) != codes.Unavailable {
		t.Errorf("ward down: %v", err)
	}
	<-calls
	if _, err := client.PushTargets(t.Context(), "other", "u"); !errors.Is(err, ward.ErrUnknownApp) {
		t.Errorf("an unknown app: %v", err)
	}
	shopApp, _ := client.App("shop")
	for user, want := range map[string]string{"u": "o-mp", "gone": ""} {
		openID, ok, err := shopApp.WeChatOpenID(t.Context(), user, "wxmp")
		if err != nil || openID != want || ok != (want != "") {
			t.Errorf("%s: %q %v %v", user, openID, ok, err)
		}
		if md := <-calls; first(md, "authorization") != "Bearer sk_shop" {
			t.Errorf("openid as %v", md)
		}
	}
	if _, ok, err := shopApp.WeChatOpenID(t.Context(), "u", "wxother"); ok || err != nil {
		t.Errorf("another app's: %v %v", ok, err)
	}
	<-calls
	if _, _, err := shopApp.WeChatOpenID(t.Context(), "broken", "wxmp"); status.Code(err) != codes.Unavailable {
		t.Errorf("ward down: %v", err)
	}
	<-calls
	if err := client.UnregisterPushToken(t.Context(), "shop", "fcm", "t-2"); err != nil {
		t.Error(err)
	}
	if md := <-calls; first(md, "authorization") != "Bearer sk_shop" {
		t.Errorf("unregister as %v", md)
	}
	if err := client.UnregisterPushToken(t.Context(), "shop", "fcm", ""); status.Code(err) != codes.InvalidArgument {
		t.Errorf("no token: %v", err)
	}
	<-calls
	if err := client.UnregisterPushToken(t.Context(), "other", "fcm", "t"); !errors.Is(err, ward.ErrUnknownApp) {
		t.Errorf("an unknown app: %v", err)
	}

	for name, cfg := range map[string]ward.ClientConfig{
		"no address":  {SecretKeys: map[string]string{"shop": "sk_test"}},
		"no keys":     {Address: "ward:9090"},
		"not a key":   {Address: "ward:9090", SecretKeys: map[string]string{"shop": "password"}},
		"no app":      {Address: "ward:9090", SecretKeys: map[string]string{"": "sk_test"}},
		"bad address": {Address: "unknown-scheme:///\x7f", SecretKeys: map[string]string{"shop": "sk_test"}},
	} {
		if _, err := ward.Dial(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	reader, err := ward.Dial(ward.ClientConfig{Address: "ward:9090", SecretKeys: map[string]string{"shop": "rk_test"}})
	if err != nil {
		t.Fatalf("a key that only reads: %v", err)
	}
	_ = reader.Close()
	// Without Insecure the connection is TLS.
	secure, err := ward.Dial(ward.ClientConfig{Address: listener.Addr().String(), SecretKeys: map[string]string{"shop": "sk_test"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secure.Close() })
	app, _ := secure.App("shop")
	if _, err := app.Users.GetUser(t.Context(), &userv1.GetUserRequest{}); err == nil {
		t.Error("TLS to a plaintext server succeeded")
	}
}

// Connect reaches ward through a disc:/// target and the interceptors of
// its options.
func TestConnect(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, calls := grpc.NewServer(), make(chan metadata.MD, 1)
	userv1.RegisterUserServiceServer(server, users{calls: calls})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	var intercepted atomic.Int32
	client, err := ward.Connect(ward.ClientConfig{Address: "disc:///ward", Insecure: true, SecretKeys: map[string]string{"shop": "sk_shop"}}, rpc.ClientOptions{
		Discoverer: disc.NewStatic(disc.Instance{Service: "ward", Addr: listener.Addr().String()}),
		UnaryInterceptors: []grpc.UnaryClientInterceptor{func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			intercepted.Add(1)
			return invoke(ctx, method, req, reply, cc, opts...)
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	app, _ := client.App("shop")
	if _, err := app.Users.GetUser(t.Context(), &userv1.GetUserRequest{UserId: "u"}); err != nil || intercepted.Load() != 1 {
		t.Fatal(err, intercepted.Load())
	}
	if md := <-calls; strings.Join(md.Get("authorization"), "|") != "Bearer sk_shop" {
		t.Errorf("as %v", md)
	}
	if _, err := ward.Connect(ward.ClientConfig{Address: "disc:///ward", SecretKeys: map[string]string{"shop": "sk_shop"}}, rpc.ClientOptions{}); err == nil {
		t.Error("a disc:/// target without a discoverer")
	}
}
