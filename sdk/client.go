package ward

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"

	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// The metadata ward reads from a backend's calls.
const (
	authorizationKey   = "authorization"
	clientIPKey        = "x-ward-client-ip"
	clientUserAgentKey = "x-ward-client-user-agent"
)

// ClientConfig says how an app's backend reaches ward.
type ClientConfig struct {
	// Address is ward's gRPC address, host:port.
	Address string `yaml:"address" json:"address" required:"true" usage:"ward's gRPC address, host:port"`
	// SecretKey is the app's sk_ secret key.
	SecretKey string `yaml:"secret_key" json:"secret_key" secret:"true" required:"true" usage:"the app's sk_ secret key"`
	// Insecure connects without TLS, inside a private network only: the
	// secret key is sent in the clear.
	Insecure bool `yaml:"insecure" json:"insecure" usage:"connect without TLS, inside a private network only"`
}

// Client calls ward as an app's backend.
type Client struct {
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

	conn *grpc.ClientConn
}

// Dial returns a client of the ward that cfg names. It connects when first
// used. opts add to the connection, such as interceptors.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("ward: Address is required")
	}
	if !strings.HasPrefix(cfg.SecretKey, "sk_") {
		return nil, errors.New("ward: SecretKey must be one that ward issued, starting with sk_")
	}
	transport := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	if cfg.Insecure {
		transport = insecure.NewCredentials()
	}
	opts = append([]grpc.DialOption{
		grpc.WithTransportCredentials(transport),
		grpc.WithChainUnaryInterceptor(authorize(cfg.SecretKey)),
	}, opts...)
	conn, err := grpc.NewClient(cfg.Address, opts...)
	if err != nil {
		return nil, err
	}
	return &Client{
		Sessions: sessionv1.NewSessionServiceClient(conn),
		Users:    userv1.NewUserServiceClient(conn),
		Access:   accessv1.NewAccessServiceClient(conn),
		Accounts: accountv1.NewAccountServiceClient(conn),
		conn:     conn,
	}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// authorize sends the secret key with every call that says of no one else who
// makes it.
func authorize(secretKey string) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if md, _ := metadata.FromOutgoingContext(ctx); len(md.Get(authorizationKey)) == 0 {
			ctx = metadata.AppendToOutgoingContext(ctx, authorizationKey, "Bearer "+secretKey)
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// AsUser makes the calls of the context as the user of an access token, in
// place of the app's backend.
func AsUser(ctx context.Context, accessToken string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, authorizationKey, "Bearer "+accessToken)
}

// ForEndUser tells ward whose request the calls of the context serve, by the
// user's address and User-Agent, so that it limits each user rather than the
// backend as a whole, and names their device in their sessions. Either may be
// empty.
func ForEndUser(ctx context.Context, ip, userAgent string) context.Context {
	if ip != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, clientIPKey, ip)
	}
	if userAgent != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, clientUserAgentKey, userAgent)
	}
	return ctx
}
