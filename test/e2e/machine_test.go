//go:build integration

package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/port/rpc"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc/metadata"
)

// An app's backend makes a machine, such as an AI agent, which signs in with
// a key of its own and calls the app's services as itself; its owner stops
// it, and the app hears of every change.
func TestMachines(t *testing.T) {
	t.Parallel()
	var target atomic.Pointer[url.URL]
	public := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target.Load()) }})
	t.Cleanup(public.Close)
	h := startAs(t, public.URL)
	base, err := url.Parse(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	target.Store(base)
	c := h.c

	shop := newClient(t, h, "Shop", "")
	other := newClient(t, h, "Other", "")
	keyOf := func(a oidcClient) (string, map[string]string) {
		secret, _ := c.do("POST", "/v1/apps/"+a.id+"/secretKeys", admin(), `{}`).body["secret"].(string)
		return secret, map[string]string{"Authorization": "Bearer " + secret}
	}
	shopSecret, backend := keyOf(shop)
	_, otherBackend := keyOf(other)
	userID := func(a oidcClient, name string) string {
		made := c.do("POST", "/v1/apps/"+a.id+"/users", admin(), `{"username":"`+name+`","passwordHash":"`+bcryptOf(t)+`"}`)
		id, _ := made.body["userId"].(string)
		return id
	}
	ada, grace, stranger := userID(shop, "ada"), userID(shop, "grace"), userID(other, "eve")

	heard := make(chan event.Message[event.MachineData], 50)
	var hooks atomic.Pointer[http.Handler]
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*hooks.Load()).ServeHTTP(w, r) }))
	t.Cleanup(receiver.Close)
	secret := createWebhook(t, c, shop.id, receiver.URL, `["machine.*"]`)
	handler, err := ward.Webhook{
		Events:     ward.Events{Machine: func(_ context.Context, m event.Message[event.MachineData]) error { heard <- m; return nil }},
		AppSecrets: map[string][]string{shop.id: {secret}},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	hooks.Store(&handler)
	// hear waits for the event of the type about the machine, skipping others.
	hear := func(kind event.Type, id string) event.Message[event.MachineData] {
		t.Helper()
		for {
			if m := received(t, heard); m.Type == kind && m.Data.Machine.MachineID == id {
				return m
			}
		}
	}
	want := func(r response, status int, why string) response {
		t.Helper()
		if r.status != status || why != "" && reason(r) != why {
			t.Fatalf("want %d %s: %d %v", status, why, r.status, r.body)
		}
		return r
	}
	ok := func(method, path string, headers map[string]string, body string) response {
		t.Helper()
		return want(c.do(method, path, headers, body), http.StatusOK, "")
	}

	org, _ := ok("POST", "/v1/organizations", backend, `{"name":"Acme"}`).body["organizationId"].(string)
	made := ok("POST", "/v1/machines", backend, `{"kind":"agent","displayName":" Helper ","ownerUserId":"`+ada+
		`","organizationId":"`+org+`","roles":["member"],"organizationRoles":["writer"],"scopes":["chat.write","tools.call","chat.write"]}`)
	machineID, _ := made.body["machineId"].(string)
	if !ward.IsMachineID(machineID) || made.body["displayName"] != "Helper" || made.body["ownerUserId"] != ada ||
		!slices.Equal(stringsOf(made.body["scopes"]), []string{"chat.write", "tools.call"}) {
		t.Fatalf("made: %v", made.body)
	}
	if m := hear(event.MachineCreated, machineID); m.Data.AppID != shop.id || m.Data.Machine.MachineID != machineID ||
		m.Data.Machine.Kind != "agent" || m.Data.Machine.OwnerUserID != ada || m.Data.Machine.OrganizationID != org {
		t.Fatalf("heard: %+v", m)
	}
	// What the backend may not do: a user or organization of another pool,
	// a bad kind, organization roles without one, and no backend at all.
	want(c.do("POST", "/v1/machines", backend, `{"kind":"agent","displayName":"x","ownerUserId":"`+stranger+`"}`), http.StatusNotFound, "USER_NOT_FOUND")
	want(c.do("POST", "/v1/machines", otherBackend, `{"kind":"agent","displayName":"x","organizationId":"`+org+`"}`), http.StatusNotFound, "ORGANIZATION_NOT_FOUND")
	want(c.do("POST", "/v1/machines", backend, `{"kind":"Agent!","displayName":"x","organizationRoles":["a"],"scopes":["a b"]}`), http.StatusBadRequest, "")
	want(c.do("POST", "/v1/machines", map[string]string{rpc.AppHeader: shop.id}, `{"kind":"agent","displayName":"x"}`), http.StatusUnauthorized, "")
	want(c.do("GET", "/v1/machines/"+machineID, otherBackend, ""), http.StatusNotFound, "MACHINE_NOT_FOUND")
	want(c.do("GET", "/v1/machines/nope", backend, ""), http.StatusNotFound, "MACHINE_NOT_FOUND")

	// The backend registers a key the machine made.
	key, publicPEM, err := ward.GenerateMachineKey()
	if err != nil {
		t.Fatal(err)
	}
	pemJSON, _ := json.Marshal(publicPEM)
	added := ok("POST", "/v1/machines/"+machineID+"/keys", backend, `{"publicKey":`+string(pemJSON)+`,"name":"laptop"}`)
	tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: public.URL, MachineID: machineID, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if added.body["keyId"] != tokens.KeyID() || added.body["algorithm"] != "ES256" {
		t.Fatalf("added: %v, want %s", added.body, tokens.KeyID())
	}
	want(c.do("POST", "/v1/machines/"+machineID+"/keys", backend, `{"publicKey":`+string(pemJSON)+`}`), http.StatusConflict, "MACHINE_KEY_EXISTS")
	want(c.do("POST", "/v1/machines/"+machineID+"/keys", backend, `{"publicKey":"nope"}`), http.StatusBadRequest, "")

	// Its token is an access token of the app, which any service verifies.
	access, err := tokens.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if again, err := tokens.Token(t.Context()); err != nil || again != access {
		t.Fatalf("a fresh token is reused: %v", err)
	}
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: public.URL, Apps: []string{shop.id}})
	if err != nil {
		t.Fatal(err)
	}
	who, err := verifier.Verify(t.Context(), access)
	if err != nil || !who.IsMachine() || who.UserID != machineID || who.MachineKind != "agent" || who.OwnerID != ada ||
		who.SessionID != "" || who.DeviceID != tokens.KeyID() || !slices.Equal(who.Roles, []string{"member"}) ||
		who.OrganizationID != org || !slices.Equal(who.OrganizationRoles, []string{"writer"}) ||
		!slices.Equal(who.Scopes, []string{"chat.write", "tools.call"}) {
		t.Fatalf("who: %+v %v", who, err)
	}
	if claims := claimsOf(t, access); claims["principal_type"] != "machine" || claims["client_id"] != machineID {
		t.Fatalf("claims: %v", claims)
	}
	// Behind a gateway, a gRPC service reads the machine from the signed
	// headers in the call's metadata, by its ID alone.
	gatewaySecret := make([]byte, 32)
	_, _ = rand.Read(gatewaySecret)
	behind, err := ward.NewVerifier(ward.VerifierConfig{Issuer: public.URL, Apps: []string{shop.id},
		GatewaySecrets: []string{base64.StdEncoding.EncodeToString(gatewaySecret)}})
	if err != nil {
		t.Fatal(err)
	}
	gateway, _ := pass.NewSigner(pass.SignerConfig{Secret: gatewaySecret})
	md := metadata.MD{}
	if err := gateway.Write(ward.MetadataCarrier(md), who.Pass()); err != nil {
		t.Fatal(err)
	}
	if ctx, err := behind.Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); err != nil {
		t.Fatal(err)
	} else if got, _ := ward.FromContext(ctx); !got.IsMachine() || got.UserID != machineID || len(ward.MetadataCarrier(md).Keys()) == 0 {
		t.Fatalf("behind a gateway: %+v", got)
	}
	ward.MetadataCarrier(md).Del(pass.HeaderApp)
	if _, err := behind.Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); err == nil {
		t.Fatal("tampered metadata passed")
	}
	// It is no user: ward's account API and userinfo refuse it.
	want(c.do("GET", "/v1/me", map[string]string{"Authorization": "Bearer " + access}, ""), http.StatusUnauthorized, "INVALID_ACCESS_TOKEN")
	// Nor does it let another device sign in.
	for _, method := range []string{"claimDeviceLogin", "approveDeviceLogin", "refuseDeviceLogin"} {
		want(c.do("POST", "/v1/me:"+method, map[string]string{"Authorization": "Bearer " + access}, `{"code":"x"}`), http.StatusUnauthorized, "INVALID_ACCESS_TOKEN")
	}
	if r := c.do("GET", "/oauth2/userinfo", map[string]string{"Authorization": "Bearer " + access}, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("userinfo: %d", r.status)
	}

	// The token endpoint's checks.
	tokenAt := func(form url.Values) response {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, c.base+"/oauth2/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		out := response{status: resp.StatusCode}
		_ = json.NewDecoder(resp.Body).Decode(&out.body)
		return out
	}
	assertion := func(signer *seal.Signer, sub, aud string, ttl time.Duration) string {
		t.Helper()
		s, err := signer.Sign(t.Context(), seal.Token{Subject: sub, Audience: []string{aud}, TTL: ttl})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ring, err := seal.NewKeyRing(seal.SigningKey{ID: tokens.KeyID(), Algorithm: "ES256", Signer: key})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: machineID, Keys: ring, TTL: time.Minute, MaxTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	grant := func(a string, extra ...string) url.Values {
		f := url.Values{"grant_type": {"client_credentials"}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {a}}
		for i := 0; i+1 < len(extra); i += 2 {
			f.Set(extra[i], extra[i+1])
		}
		return f
	}
	once := assertion(signer, machineID, public.URL+"/oauth2/token", time.Minute)
	if r := tokenAt(grant(once, "scope", "chat.write", "audience", shop.id)); r.status != http.StatusOK || r.body["scope"] != "chat.write" {
		t.Fatalf("a narrower token: %d %v", r.status, r.body)
	}
	for name, tc := range map[string]struct {
		form   url.Values
		status int
		code   string
	}{
		"replayed":       {grant(once), http.StatusUnauthorized, "invalid_client"},
		"another scope":  {grant(assertion(signer, machineID, public.URL, time.Minute), "scope", "admin"), http.StatusBadRequest, "invalid_scope"},
		"another app":    {grant(assertion(signer, machineID, public.URL, time.Minute), "audience", other.id), http.StatusBadRequest, "invalid_target"},
		"another ward":   {grant(assertion(signer, machineID, "https://elsewhere.example", time.Minute)), http.StatusUnauthorized, "invalid_client"},
		"too long":       {grant(assertion(signer, machineID, public.URL, time.Hour)), http.StatusUnauthorized, "invalid_client"},
		"not a machine":  {grant(assertion(signer, ada, public.URL, time.Minute)), http.StatusUnauthorized, "invalid_client"},
		"not a JWT":      {grant("x.y"), http.StatusUnauthorized, "invalid_client"},
		"another client": {grant(assertion(signer, machineID, public.URL, time.Minute), "client_id", "machine_x"), http.StatusUnauthorized, "invalid_client"},
		"with a secret":  {grant("x", "client_secret", "y"), http.StatusBadRequest, "invalid_request"},
	} {
		if r := tokenAt(tc.form); r.status != tc.status || r.body["error"] != tc.code {
			t.Errorf("%s: %d %v", name, r.status, r.body)
		}
	}
	// A forged key of the same kid signs nothing.
	_, forged, _ := ed25519.GenerateKey(rand.Reader)
	forgedRing, _ := seal.NewKeyRing(seal.SigningKey{ID: tokens.KeyID(), Algorithm: "EdDSA", Signer: forged})
	forger, _ := seal.NewSigner(seal.SignerConfig{Issuer: machineID, Keys: forgedRing, TTL: time.Minute})
	if r := tokenAt(grant(assertion(forger, machineID, public.URL, time.Minute))); r.status != http.StatusUnauthorized {
		t.Fatalf("forged: %d", r.status)
	}
	if discovery := c.do("GET", "/.well-known/openid-configuration", nil, ""); !slices.Contains(stringsOf(discovery.body["token_endpoint_auth_methods_supported"]), "private_key_jwt") {
		t.Fatalf("discovery: %v", discovery.body)
	}

	// A connector enrolls a key of its own with a one-time code.
	code, _ := ok("POST", "/v1/machines/"+machineID+":createEnrollmentCode", backend, `{}`).body["code"].(string)
	second, _, _ := ward.GenerateMachineKey()
	enrolled, err := ward.EnrollMachine(t.Context(), nil, public.URL, code, second, "sandbox")
	if err != nil || enrolled.MachineID != machineID || enrolled.KeyID == "" {
		t.Fatalf("enrolled: %+v %v", enrolled, err)
	}
	if _, err := ward.EnrollMachine(t.Context(), nil, public.URL, code, second, "again"); err == nil {
		t.Fatal("a code worked twice")
	}
	want(c.do("POST", "/v1/machines:enroll", nil, `{"code":"`+code+`","publicKey":`+string(pemJSON)+`}`), http.StatusBadRequest, "INVALID_ENROLLMENT_CODE")
	fromSandbox, _ := ward.NewMachineTokens(ward.MachineConfig{Issuer: public.URL, MachineID: machineID, Key: second, Scopes: []string{"tools.call"}})
	if tok, err := fromSandbox.Token(t.Context()); err != nil || claimsOf(t, tok)["device_id"] != enrolled.KeyID {
		t.Fatalf("enrolled token: %v", err)
	}

	// The backend manages it.
	if got := ok("POST", "/v1/machines/"+machineID+":update", backend, `{"displayName":"Helper 2","scopes":["chat.write"]}`); got.body["displayName"] != "Helper 2" || len(stringsOf(got.body["keys"])) != 2 {
		t.Fatalf("updated: %v", got.body)
	}
	backendMade := ok("POST", "/v1/machines", backend, `{"kind":"bot","displayName":"Nightly"}`).body["machineId"].(string)
	first := ok("GET", "/v1/machines?pageSize=1", backend, "")
	next, _ := first.body["nextPageToken"].(string)
	if second := ok("GET", "/v1/machines?pageSize=1&pageToken="+next, backend, ""); next == "" ||
		second.body["machines"].([]any)[0].(map[string]any)["machineId"] != backendMade {
		t.Fatalf("pages: %v %v", first.body, second.body)
	}
	if mine := ok("GET", "/v1/machines?ownerUserId="+ada, backend, ""); len(mine.body["machines"].([]any)) != 1 {
		t.Fatalf("by owner: %v", mine.body)
	}
	if none := ok("GET", "/v1/machines?ownerUserId=nope", backend, ""); len(none.body["machines"].([]any)) != 0 {
		t.Fatalf("by a bad owner: %v", none.body)
	}

	// Its owner sees and stops it; another user cannot.
	login := func(name string) map[string]string {
		r := ok("POST", "/v1/sessions:login", backend, `{"identifier":"`+name+`","password":"`+password+`"}`)
		return map[string]string{"Authorization": "Bearer " + r.body["accessToken"].(string)}
	}
	asAda, asGrace := login("ada"), login("grace")
	if mine := ok("GET", "/v1/me/machines", asAda, ""); len(mine.body["machines"].([]any)) != 1 {
		t.Fatalf("mine: %v", mine.body)
	}
	if theirs := ok("GET", "/v1/me/machines", asGrace, ""); len(theirs.body["machines"].([]any)) != 0 {
		t.Fatalf("grace's: %v", theirs.body)
	}
	want(c.do("POST", "/v1/me/machines/"+machineID+":disable", asGrace, `{}`), http.StatusNotFound, "MACHINE_NOT_FOUND")
	want(c.do("POST", "/v1/machines", asAda, `{"kind":"agent","displayName":"x"}`), http.StatusForbidden, "")
	ok("POST", "/v1/me/machines/"+machineID+"/keys/"+enrolled.KeyID+":delete", asAda, `{}`)
	want(c.do("POST", "/v1/me/machines/"+machineID+"/keys/"+enrolled.KeyID+":delete", asAda, `{}`), http.StatusNotFound, "MACHINE_KEY_NOT_FOUND")
	if got := ok("POST", "/v1/me/machines/"+machineID+":disable", asAda, `{}`); got.body["disabled"] != true {
		t.Fatalf("disabled: %v", got.body)
	}
	stopped, _ := ward.NewMachineTokens(ward.MachineConfig{Issuer: public.URL, MachineID: machineID, Key: key})
	_, err = stopped.Token(t.Context())
	if refused, ok := errors.AsType[*ward.TokenError](err); !ok || refused.Code != "invalid_client" {
		t.Fatalf("a disabled machine: %v", err)
	}
	if m := hear(event.MachineUpdated, machineID); m.Data.Machine.DisplayName != "Helper 2" || m.Data.Machine.Disabled {
		t.Fatalf("heard of the update: %+v", m)
	}
	if m := hear(event.MachineUpdated, machineID); !m.Data.Machine.Disabled {
		t.Fatalf("heard of the stop: %+v", m)
	}
	ok("POST", "/v1/machines/"+machineID+":enable", backend, `{}`)
	if _, err := stopped.Token(t.Context()); err != nil {
		t.Fatal(err)
	}
	ok("POST", "/v1/machines/"+machineID+"/keys/"+tokens.KeyID()+":delete", backend, `{}`)
	events := ok("GET", "/v1/machines/"+machineID+"/events?pageSize=200", backend, "").body["events"].([]any)
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.(map[string]any)["type"].(string))
	}
	for _, kind := range []string{"created", "key_added", "enrolled", "updated", "key_removed", "disabled", "enabled", "token_rejected"} {
		if !slices.Contains(kinds, kind) {
			t.Errorf("no %s in %v", kind, kinds)
		}
	}

	// Deleting the owner deletes the machine; the backend deletes its own.
	ok("POST", "/v1/me/machines/"+machineID+":delete", asAda, `{}`)
	want(c.do("GET", "/v1/machines/"+machineID, backend, ""), http.StatusNotFound, "MACHINE_NOT_FOUND")
	hear(event.MachineDeleted, machineID)
	owned := ok("POST", "/v1/machines", backend, `{"kind":"agent","displayName":"Grace's","ownerUserId":"`+grace+`"}`).body["machineId"].(string)
	ok("POST", "/v1/apps/"+shop.id+"/users/"+grace+":delete", admin(), `{}`)
	hear(event.MachineDeleted, owned)
	want(c.do("GET", "/v1/machines/"+owned, backend, ""), http.StatusNotFound, "MACHINE_NOT_FOUND")
	// The edges: bad IDs, another app's machine, callers who are not the
	// backend or a user, keys that expire, codes of a stopped machine.
	appOnly := map[string]string{rpc.AppHeader: shop.id}
	gone := "machine_0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f"
	for _, tc := range []struct {
		method, path string
		headers      map[string]string
		body         string
		status       int
	}{
		{"POST", "/v1/machines", backend, `{"kind":"agent","displayName":"x","ownerUserId":"nope"}`, http.StatusNotFound},
		{"POST", "/v1/machines", backend, `{"kind":"agent","displayName":"x","organizationId":"nope"}`, http.StatusNotFound},
		{"GET", "/v1/machines", appOnly, "", http.StatusUnauthorized},
		{"GET", "/v1/machines?pageToken=!!", backend, "", http.StatusBadRequest},
		{"GET", "/v1/me/machines", appOnly, "", http.StatusUnauthorized},
		{"GET", "/v1/machines/" + backendMade, appOnly, "", http.StatusUnauthorized},
		{"POST", "/v1/machines/" + gone + ":update", backend, `{"displayName":"x"}`, http.StatusNotFound},
		{"POST", "/v1/machines/nope:update", backend, `{"displayName":"x"}`, http.StatusNotFound},
		{"POST", "/v1/machines/" + backendMade + ":update", backend, `{"displayName":""}`, http.StatusBadRequest},
		{"POST", "/v1/machines/" + backendMade + ":disable", otherBackend, `{}`, http.StatusNotFound},
		{"POST", "/v1/machines/nope:delete", backend, `{}`, http.StatusNotFound},
		{"POST", "/v1/machines/" + gone + ":delete", backend, `{}`, http.StatusNotFound},
		{"POST", "/v1/me/machines/" + backendMade + ":delete", appOnly, `{}`, http.StatusUnauthorized},
		{"POST", "/v1/machines/nope/keys", backend, `{"publicKey":"x"}`, http.StatusNotFound},
		{"POST", "/v1/machines/" + gone + "/keys", backend, `{"publicKey":` + string(pemJSON) + `}`, http.StatusNotFound},
		{"POST", "/v1/machines/nope/keys/k:delete", backend, `{}`, http.StatusNotFound},
		{"POST", "/v1/machines/" + gone + "/keys/k:delete", backend, `{}`, http.StatusNotFound},
		{"POST", "/v1/machines/nope:createEnrollmentCode", backend, `{}`, http.StatusNotFound},
		{"POST", "/v1/machines/" + backendMade + ":createEnrollmentCode", otherBackend, `{}`, http.StatusNotFound},
		{"GET", "/v1/machines/nope/events", backend, "", http.StatusNotFound},
		{"GET", "/v1/machines/" + backendMade + "/events?pageToken=!!", backend, "", http.StatusBadRequest},
		{"GET", "/v1/machines/" + backendMade + "/events", otherBackend, "", http.StatusNotFound},
		{"POST", "/v1/machines:enroll", nil, `{"code":"nope","publicKey":"x"}`, http.StatusBadRequest},
	} {
		if r := c.do(tc.method, tc.path, tc.headers, tc.body); r.status != tc.status {
			t.Errorf("%s %s: %d %v, want %d", tc.method, tc.path, r.status, r.body, tc.status)
		}
	}
	// A key that expires, and a code that no longer works for a disabled
	// machine, nor with a bad key.
	expiring, expiringPEM, _ := ward.GenerateMachineKey()
	expiringJSON, _ := json.Marshal(expiringPEM)
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if k := ok("POST", "/v1/machines/"+backendMade+"/keys", backend, `{"publicKey":`+string(expiringJSON)+`,"expireTime":"`+at+`"}`); k.body["expireTime"] == nil {
		t.Errorf("expiring key: %v", k.body)
	}
	_ = expiring
	stale, _ := ok("POST", "/v1/machines/"+backendMade+":createEnrollmentCode", backend, `{}`).body["code"].(string)
	want(c.do("POST", "/v1/machines:enroll", nil, `{"code":"`+stale+`","publicKey":"x"}`), http.StatusBadRequest, "")
	if got := ok("POST", "/v1/machines/"+backendMade+":disable", backend, `{}`); got.body["disabled"] != true {
		t.Fatalf("backend disable: %v", got.body)
	}
	want(c.do("POST", "/v1/machines:enroll", nil, `{"code":"`+stale+`","publicKey":`+string(pemJSON)+`}`), http.StatusBadRequest, "INVALID_ENROLLMENT_CODE")
	// The token endpoint takes no browser, no repeats and no Basic client.
	for name, set := range map[string]func(*http.Request){
		"from a browser": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"with Basic":     func(r *http.Request) { r.SetBasicAuth("a", "b") },
	} {
		form := grant("x")
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, c.base+"/oauth2/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		set(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	repeated := grant("x")
	repeated.Add("scope", "a")
	repeated.Add("scope", "b")
	if r := tokenAt(repeated); r.status != http.StatusBadRequest || r.body["error"] != "invalid_request" {
		t.Errorf("repeated: %d %v", r.status, r.body)
	}
	// A machine whose owner may no longer sign in gets no token.
	carol := userID(shop, "carol")
	carols := ok("POST", "/v1/machines", backend, `{"kind":"agent","displayName":"Carol's","ownerUserId":"`+carol+`"}`).body["machineId"].(string)
	ok("POST", "/v1/machines/"+carols+"/keys", backend, `{"publicKey":`+string(pemJSON)+`}`)
	ok("POST", "/v1/apps/"+shop.id+"/users/"+carol+":disable", admin(), `{}`)
	ownerless, _ := ward.NewMachineTokens(ward.MachineConfig{Issuer: public.URL, MachineID: carols, Key: key})
	_, err = ownerless.Token(t.Context())
	if refused, ok := errors.AsType[*ward.TokenError](err); !ok || refused.Code != "invalid_client" {
		t.Fatalf("a disabled owner's machine: %v", err)
	}
	ok("POST", "/v1/machines/"+backendMade+":delete", backend, `{}`)

	// The SDK's client reaches the same service.
	client, err := ward.Dial(ward.ClientConfig{Address: h.svc.GRPCAddr().String(), SecretKeys: map[string]string{shop.id: shopSecret}, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	app, _ := client.App(shop.id)
	if m, err := app.Machines.CreateMachine(context.Background(), &machinev1.CreateMachineRequest{Kind: "executor", DisplayName: "Runner"}); err != nil || !strings.HasPrefix(m.GetMachineId(), ward.MachinePrefix) {
		t.Fatalf("over gRPC: %v %v", m, err)
	}
	h.secretsStayOutOfLogs(t, code, access, base64.RawURLEncoding.EncodeToString([]byte(shopSecret)))
}
