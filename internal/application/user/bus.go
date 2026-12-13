// Package user lists the use cases of the user module for the ports that
// call them.
package user

import (
	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/pkg/usecase"
)

// CommandBus holds the user commands, which an app calls for its end users.
type CommandBus struct {
	Register                usecase.Command[command.RegisterCommand]
	VerifyEmail             usecase.Command[command.VerifyEmailCommand]
	ResendVerificationEmail usecase.Command[command.ResendVerificationEmailCommand]
	RequestPasswordReset    usecase.Command[command.RequestPasswordResetCommand]
	ResetPassword           usecase.Command[command.ResetPasswordCommand]
}
