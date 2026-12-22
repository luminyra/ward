package ward

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// The metadata ward reads from a backend's calls.
const (
	authorizationKey   = "authorization"
	clientIPKey        = "x-ward-client-ip"
	clientUserAgentKey = "x-ward-client-user-agent"
)

// ErrUnknownApp reports an app that the client has no secret key of.
var ErrUnknownApp = errors.New("ward: no secret key for the app")

// ClientConfig says how a backend reaches ward, for the apps it serves.
type ClientConfig struct {
	// Address is ward's gRPC address: host:port, or disc:///ward with a discoverer.
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"ward's gRPC address, host:port or disc:///ward"`
	// SecretKeys are the sk_ secret keys of the apps, by app ID. A backend
	// of one app has one.
	SecretKeys map[string]string `toml:"secret_keys" json:"secret_keys" env:"SECRET_KEYS" secret:"true" required:"true" usage:"the apps' sk_ secret keys, by app ID"`
	// Insecure connects without TLS, inside a private network only: the
	// secret keys are sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"connect without TLS, inside a private network only"`
}

// Client calls ward for the apps whose secret keys it has, over one
// connection. It is safe for concurrent use.
type Client struct {
	conn *grpc.ClientConn
	apps map[string]*App
}

// App calls ward as the backend of one app, with its secret key.
type App struct {
	// ID is the app's ID.
	ID string
	// Sessions signs users in and refreshes and ends their sessions.
	Sessions sessionv1.SessionServiceClient
	// Users signs users up, resets passwords, and looks users and their
	// push targets up.
	Users userv1.UserServiceClient
	// Access manages organizations and roles.
	Access accessv1.AccessServiceClient
	// Accounts is what a signed-in user does with their own account: call it
	// with a context from AsUser.
	Accounts accountv1.AccountServiceClient
	// Machines makes and manages the app's machines, such as AI agents, and
	// their keys and enrollment codes.
	Machines machinev1.MachineServiceClient
}

// Dial returns a client of the ward that cfg names. It connects when first
// used. opts add to the connection, such as interceptors. Statuses come back
// as ward returned them.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect returns a client of the ward that cfg names over a connection that
// github.com/luminyra/trans/rpc dials with opts. It connects when first
// used. cfg.Address may be disc:///ward when opts.Discoverer can resolve it,
// and opts carry the interceptors and stats handlers of the calls, such as
// those that github.com/luminyra/obs/oteltrans.Client returns. The calls
// use TLS, from opts.TLS when it is set, unless cfg.Insecure.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("ward: Address is required")
	}
	if len(cfg.SecretKeys) == 0 {
		return nil, errors.New("ward: SecretKeys is required")
	}
	for id, key := range cfg.SecretKeys {
		if id == "" || !strings.HasPrefix(key, "sk_") {
			return nil, fmt.Errorf("ward: the secret key of app %q must be one that ward issued, starting with sk_", id)
		}
	}
	if cfg.Insecure {
		opts.TLS = nil
	} else if opts.TLS == nil {
		opts.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	conn, err := rpc.Dial(cfg.Address, opts)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, apps: make(map[string]*App, len(cfg.SecretKeys))}
	for id, key := range cfg.SecretKeys {
		cc := keyed{conn, "Bearer " + key}
		c.apps[id] = &App{
			ID:       id,
			Sessions: sessionv1.NewSessionServiceClient(cc),
			Users:    userv1.NewUserServiceClient(cc),
			Access:   accessv1.NewAccessServiceClient(cc),
			Accounts: accountv1.NewAccountServiceClient(cc),
			Machines: machinev1.NewMachineServiceClient(cc),
		}
	}
	return c, nil
}

// App returns the client of the app appID, or an error matching
// ErrUnknownApp without its secret key.
func (c *Client) App(appID string) (*App, error) {
	if a, ok := c.apps[appID]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("%w %q", ErrUnknownApp, appID)
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// keyed sends an app's secret key with every call that says of no one else
// who makes it.
type keyed struct {
	cc            *grpc.ClientConn
	authorization string
}

func (k keyed) authorize(ctx context.Context) context.Context {
	if md, _ := metadata.FromOutgoingContext(ctx); len(md.Get(authorizationKey)) == 0 {
		ctx = metadata.AppendToOutgoingContext(ctx, authorizationKey, k.authorization)
	}
	return ctx
}

func (k keyed) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return k.cc.Invoke(k.authorize(ctx), method, args, reply, opts...)
}

func (k keyed) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return k.cc.NewStream(k.authorize(ctx), desc, method, opts...)
}

// AsUser makes the calls of the context as the user of an access token, in
// place of the app's backend. It replaces an authorization the context
// already carries, such as an earlier AsUser: ward refuses a call with more
// than one.
func AsUser(ctx context.Context, accessToken string) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(authorizationKey, "Bearer "+accessToken)
	return metadata.NewOutgoingContext(ctx, md)
}

// ForEndUser tells ward whose request the calls of the context serve, by the
// user's address and User-Agent, so that it limits each user rather than the
// backend as a whole, and names their device in their sessions. Each replaces
// what the context already carries, as from an earlier ForEndUser, unless it is
// empty.
func ForEndUser(ctx context.Context, ip, userAgent string) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	if ip != "" {
		md.Set(clientIPKey, ip)
	}
	if userAgent != "" {
		md.Set(clientUserAgentKey, userAgent)
	}
	return metadata.NewOutgoingContext(ctx, md)
}

// PushTarget is where push notifications of one provider reach the device of
// one of a user's open sessions.
type PushTarget struct {
	// SessionID names the session, as session.ended does.
	SessionID string
	// Provider is apns, apns_voip, fcm or wns.
	Provider string
	Token    string
	// Environment is sandbox or production for the APNs providers, and empty
	// for the others.
	Environment string
	// Device is the session's device.
	Device event.Device
	// UpdateTime is when the client set the token.
	UpdateTime time.Time
}

// PushTargets returns the push tokens of the user's open sessions, oldest
// session first, and none for a user ward does not have.
func (a *App) PushTargets(ctx context.Context, userID string) ([]PushTarget, error) {
	resp, err := a.Users.ListPushTargets(ctx, &userv1.ListPushTargetsRequest{UserId: userID})
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	targets := make([]PushTarget, len(resp.GetPushTargets()))
	for i, t := range resp.GetPushTargets() {
		d := t.GetDevice()
		targets[i] = PushTarget{
			SessionID: t.GetSessionId(), Provider: t.GetProvider(), Token: t.GetToken(), Environment: t.GetEnvironment(),
			Device: event.Device{
				DeviceID: d.GetDeviceId(), Platform: d.GetPlatform(), Name: d.GetName(), Model: d.GetModel(), AppVersion: d.GetAppVersion(),
			},
		}
		if t.GetUpdateTime() != nil {
			targets[i].UpdateTime = t.GetUpdateTime().AsTime()
		}
	}
	return targets, nil
}

// WeChatOpenID returns the openid of the user in the WeChat app wechatAppID,
// as WeChat Pay's JSAPI and Mini Program payments ask for, from the WeChat
// identities ward keeps of them: those they signed in with, and those the
// operator imported. ok is false when ward knows none, as for a user who
// never signed in with that WeChat app.
func (a *App) WeChatOpenID(ctx context.Context, userID, wechatAppID string) (openID string, ok bool, err error) {
	resp, err := a.Users.ListUserIdentities(ctx, &userv1.ListUserIdentitiesRequest{UserId: userID})
	if status.Code(err) == codes.NotFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for _, i := range resp.GetIdentities() {
		if openID := i.GetOpenIds()[wechatAppID]; openID != "" {
			return openID, true, nil
		}
	}
	return "", false, nil
}

// UnregisterPushToken tells ward that a provider no longer takes a token,
// so that ward clears it from whichever of the app's sessions holds it. A
// token that no session holds is no error.
func (a *App) UnregisterPushToken(ctx context.Context, provider, token string) error {
	_, err := a.Users.UnregisterPushToken(ctx, &userv1.UnregisterPushTokenRequest{Provider: provider, Token: token})
	return err
}

// PushTargets is App.PushTargets of the app appID.
func (c *Client) PushTargets(ctx context.Context, appID, userID string) ([]PushTarget, error) {
	a, err := c.App(appID)
	if err != nil {
		return nil, err
	}
	return a.PushTargets(ctx, userID)
}

// UnregisterPushToken is App.UnregisterPushToken of the app appID.
func (c *Client) UnregisterPushToken(ctx context.Context, appID, provider, token string) error {
	a, err := c.App(appID)
	if err != nil {
		return err
	}
	return a.UnregisterPushToken(ctx, provider, token)
}
