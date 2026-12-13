// Package rpc implements ward's gRPC services. The same handlers serve
// native gRPC and the HTTP/JSON gateway.
package rpc

import (
	"errors"

	"github.com/luminyra/trans/rest"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
)

// Servers are ward's service implementations.
type Servers struct {
	User    *UserServer
	Session *SessionServer
	App     *AppServer
}

// RegisterServices serves every ward service through the gateway, which
// also registers them on its gRPC endpoint.
func RegisterServices(gateway *rest.Gateway, s Servers) error {
	return errors.Join(
		userv1.RegisterUserServiceTrans(gateway, s.User),
		sessionv1.RegisterSessionServiceTrans(gateway, s.Session),
		appv1.RegisterAppServiceTrans(gateway, s.App),
	)
}
