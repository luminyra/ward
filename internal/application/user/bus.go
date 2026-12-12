// Package user lists the use cases of the user module for the ports that
// call them.
package user

import (
	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

type CommandBus struct {
	Register                usecase.Command[command.RegisterCommand, struct{}]
	VerifyEmail             usecase.Command[command.VerifyEmailCommand, struct{}]
	ResendVerificationEmail usecase.Command[command.ResendVerificationEmailCommand, struct{}]
	RequestPasswordReset    usecase.Command[command.RequestPasswordResetCommand, struct{}]
	ResetPassword           usecase.Command[command.ResetPasswordCommand, struct{}]
}
