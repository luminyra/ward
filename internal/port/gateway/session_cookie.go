package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/luminyra/trans"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The paths of the SessionService methods, as session.proto maps them.
var (
	loginPath      = sessionPath("Login")
	sendCodePath   = sessionPath("SendCode")
	codeSignInPath = sessionPath("SignInWithCode")
	factorPath     = sessionPath("VerifyFactor")
	passkeyPath    = sessionPath("BeginPasskey")
	passkeyInPath  = sessionPath("SignInWithPasskey")
	beginDevice    = sessionPath("BeginDeviceLogin")
	getDevice      = sessionPath("GetDeviceLogin")
	deviceInPath   = sessionPath("SignInWithDevice")
	cancelDevice   = sessionPath("CancelDeviceLogin")
	refreshPath    = sessionPath("Refresh")
	logoutPath     = sessionPath("Logout")
)

// sessionPaths are the paths SessionCookies handles.
var sessionPaths = []string{
	loginPath, sendCodePath, codeSignInPath, factorPath, passkeyPath, passkeyInPath,
	beginDevice, getDevice, deviceInPath, cancelDevice, refreshPath, logoutPath,
}

// maxSessionBody bounds the session requests this wrapper reads.
const maxSessionBody = 64 << 10

// sessionPath returns the path of a SessionService method's POST binding.
func sessionPath(method protoreflect.Name) string {
	var rule *annotations.HttpRule
	if m := sessionv1.File_ward_session_v1_session_proto.Services().ByName("SessionService").Methods().ByName(method); m != nil {
		rule, _ = proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule)
	}
	if rule.GetPost() == "" {
		panic("gateway: session.proto has no POST binding for " + string(method))
	}
	return rule.GetPost()
}

// CookieName names the cookie that holds an app's refresh token. The
// __Host- prefix makes browsers keep it to ward's own host, over HTTPS,
// for every path.
func CookieName(appID uuid.UUID) string { return "__Host-ward_rt_" + appID.String() }

// SessionCookies keeps browsers' refresh tokens in HttpOnly cookies, out of
// reach of page scripts. For a browser call to SessionService, one that
// names an app and sends neither a secret key nor the admin token, it moves the refresh token from the
// response body into the app's cookie, and from the cookie into the body of
// Refresh and Logout requests that do not carry one. Logout and rejected
// refreshes clear the cookie. Other requests pass through.
//
// These methods take no access token, so one that a page attaches to every
// request is dropped: left in, an expired one would fail the refresh that is
// meant to replace it, and end the browser's session.
//
// The cookie is SameSite=Strict, so only pages on the same site as ward,
// which all apps share, send it; the CORS check then holds those pages to
// the origins the app allows.
func SessionCookies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appID, err := uuid.Parse(r.Header.Get(rpc.AppHeader))
		authorization := r.Header.Get("Authorization")
		if r.Method != http.MethodPost || err != nil || authorization != "" && !rpc.IsAccessToken(authorization) ||
			!slices.Contains(sessionPaths, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Authorization")
		name := CookieName(appID)
		// The other calls carry no refresh token.
		if r.URL.Path == refreshPath || r.URL.Path == logoutPath {
			if err := fillRefreshToken(w, r, name); err != nil {
				trans.WriteError(w, r, errSessionBody)
				return
			}
		}
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		body := rec.body.Bytes()
		switch {
		case r.URL.Path == logoutPath && rec.status == http.StatusOK,
			r.URL.Path == refreshPath && rec.status == http.StatusUnauthorized:
			http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		case rec.status == http.StatusOK:
			moved, err := moveTokenToCookie(w, name, body)
			if err != nil {
				trans.WriteError(w, r, errSessionResponse)
				return
			}
			body = moved
		}
		for k, v := range rec.header { // Add, keeping the CORS headers already set.
			w.Header()[k] = append(w.Header()[k], v...)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(rec.status)
		_, _ = w.Write(body)
	})
}

// protoJSON reads the gateway's messages, whichever spelling of a field name
// they use.
var protoJSON = protojson.UnmarshalOptions{DiscardUnknown: true}

// fillRefreshToken puts the cookie's token into a request body that names
// none. The body may be empty, as a browser's refresh often is.
func fillRefreshToken(w http.ResponseWriter, r *http.Request, cookieName string) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSessionBody))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	// Every field of LogoutRequest is one of RefreshRequest, which also keeps
	// the organization a browser asks for.
	var request sessionv1.RefreshRequest
	if err := protoJSON.Unmarshal(data, &request); err != nil {
		return err
	}
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" && request.GetRefreshToken() == "" {
		request.RefreshToken = c.Value
		if data, err = protojson.Marshal(&request); err != nil {
			return err
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	r.Header.Set("Content-Length", strconv.Itoa(len(data)))
	r.Header.Set("Content-Type", "application/json")
	return nil
}

// refreshTokenField is the field of Tokens that a page must not see.
var refreshTokenField = (&sessionv1.Tokens{}).ProtoReflect().Descriptor().Fields().ByName("refresh_token")

// moveTokenToCookie sets the cookie from a Tokens response and returns the
// body without the refresh token, otherwise as the gateway wrote it. It
// fails on a body it cannot read, which may hold the token and so must not
// reach the page.
func moveTokenToCookie(w http.ResponseWriter, cookieName string, body []byte) ([]byte, error) {
	var tokens sessionv1.Tokens
	if err := protoJSON.Unmarshal(body, &tokens); err != nil {
		return nil, err
	}
	if tokens.GetRefreshToken() == "" {
		return body, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	delete(fields, refreshTokenField.JSONName())
	delete(fields, string(refreshTokenField.Name()))
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	cookie := &http.Cookie{
		Name: cookieName, Value: tokens.GetRefreshToken(), Path: "/",
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
	if expires := tokens.GetRefreshTokenExpireTime(); expires != nil {
		cookie.MaxAge = max(int(time.Until(expires.AsTime()).Seconds()), 1)
	}
	http.SetCookie(w, cookie)
	return out, nil
}

// recorder buffers a response so the wrapper can rewrite it.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}
