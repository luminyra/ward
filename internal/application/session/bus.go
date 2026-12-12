// Package session lists the use cases of the session module for the ports
// that call them.
package session

import (
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

type CommandBus struct {
	Login   usecase.Command[command.LoginCommand, command.Tokens]
	Refresh usecase.Command[command.RefreshCommand, command.Tokens]
	Logout  usecase.Command[command.LogoutCommand, struct{}]
}
