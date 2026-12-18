// Package rpc implements ward's gRPC services. The same handlers serve
// native gRPC and the HTTP/JSON gateway.
package rpc

import (
	"errors"

	"github.com/luminyra/trans/rest"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
)

// Servers are ward's service implementations.
type Servers struct {
	User      *UserServer
	Account   *AccountServer
	Session   *SessionServer
	App       *AppServer
	UserAdmin *UserAdminServer
	Access    *AccessServer
	Machine   *MachineServer
}

// RegisterServices serves every ward service through the gateway, which
// also registers them on its gRPC endpoint.
func RegisterServices(gateway *rest.Gateway, s Servers) error {
	return errors.Join(
		userv1.RegisterUserServiceTrans(gateway, s.User),
		accountv1.RegisterAccountServiceTrans(gateway, s.Account),
		sessionv1.RegisterSessionServiceTrans(gateway, s.Session),
		appv1.RegisterAppServiceTrans(gateway, s.App),
		userv1.RegisterUserAdminServiceTrans(gateway, s.UserAdmin),
		accessv1.RegisterAccessServiceTrans(gateway, s.Access),
		machinev1.RegisterMachineServiceTrans(gateway, s.Machine),
	)
}
