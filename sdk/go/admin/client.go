// Package admin calls ward's operator API from a trusted Go backend.
// For app-scoped operations use github.com/luminyra/ward/sdk/go.
package admin

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"strings"

	"github.com/luminyra/trans/rpc"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// ClientConfig identifies the server. Credentials belong to each request.
type ClientConfig struct {
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"ward's gRPC address, host:port or disc:///ward"`
	// Insecure sends tokens in cleartext. Only use it on a private network.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE"`
}

// Client shares a connection across operators. Use [AsOperator] for each call.
type Client struct {
	conn  *grpc.ClientConn
	Apps  appv1.AppServiceClient
	Users userv1.UserAdminServiceClient
}

// Dial connects on first use with TLS by default and preserves server statuses.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect accepts discovery, TLS and middleware options from trans/rpc.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if strings.TrimSpace(cfg.Address) == "" {
		return nil, errors.New("ward/admin: Address is required")
	}
	conn, err := rpc.DialTLS(cfg.Address, cfg.Insecure, opts)
	if err != nil {
		return nil, err
	}
	cc := rpc.WithContext(conn, authorize)
	return &Client{
		conn:  conn,
		Apps:  appv1.NewAppServiceClient(cc),
		Users: userv1.NewUserAdminServiceClient(cc),
	}, nil
}

// Close closes the shared connection.
func (c *Client) Close() error { return c.conn.Close() }

// ErrOperatorToken reports a missing or malformed credential before dispatch.
var ErrOperatorToken = errors.New("ward/admin: AsOperator requires Ward's admin_token or the access token of a Ward administrator")

type operatorKey struct{}

// A named type keeps context.String from printing the raw token.
type operatorToken string

// AsOperator supplies Ward's admin_token or the access token of a Ward administrator.
// Pass the raw token without "Bearer ". The server verifies it and checks roles.
func AsOperator(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, operatorKey{}, operatorToken(token))
}

// An admin_token may be opaque. Refuse known backend and read-only keys.
var secret = regexp.MustCompile(`^(?:[a-z]+_)?(?:sk|rk|bk|mo|mr|mk)_`)
var printable = regexp.MustCompile(`^[!-~]+$`)

func authorize(ctx context.Context) (context.Context, error) {
	value, _ := ctx.Value(operatorKey{}).(operatorToken)
	token := string(value)
	if !printable.MatchString(token) || secret.MatchString(token) {
		return ctx, ErrOperatorToken
	}
	// Discard any delegated identity without changing the caller's metadata.
	md, _ := metadata.FromOutgoingContext(ctx)
	maps.DeleteFunc(md, func(key string, _ []string) bool {
		return strings.HasPrefix(key, "identity-") || key == "x-ward-app" || key == "x-ward-for-app"
	})
	return rpc.WithBearer(metadata.NewOutgoingContext(ctx, md), token), nil
}
