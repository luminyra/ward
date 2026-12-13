// Package session lists the use cases of the session module for the ports
// that call them.
package session

import (
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/pkg/usecase"
)

// CommandBus holds the session commands, which sign end users in and out.
type CommandBus struct {
	Login   usecase.CommandWithResult[command.LoginCommand, command.Tokens]
	Refresh usecase.CommandWithResult[command.RefreshCommand, command.Tokens]
	Logout  usecase.Command[command.LogoutCommand]
}
