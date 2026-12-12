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
	Registration      *RegistrationServer
	EmailVerification *EmailVerificationServer
	PasswordReset     *PasswordResetServer
	Session           *SessionServer
	AppAdmin          *AppAdminServer
}

// RegisterServices serves every ward service through the gateway, which
// also registers them on its gRPC endpoint.
func RegisterServices(gateway *rest.Gateway, s Servers) error {
	return errors.Join(
		userv1.RegisterRegistrationServiceTrans(gateway, s.Registration),
		userv1.RegisterEmailVerificationServiceTrans(gateway, s.EmailVerification),
		userv1.RegisterPasswordResetServiceTrans(gateway, s.PasswordReset),
		sessionv1.RegisterSessionServiceTrans(gateway, s.Session),
		appv1.RegisterAppAdminServiceTrans(gateway, s.AppAdmin),
	)
}
