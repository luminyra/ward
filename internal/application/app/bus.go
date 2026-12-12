// Package app lists the use cases of the app module for the ports that call
// them.
package app

import (
	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

type CommandBus struct {
	CreateApp         usecase.Command[command.CreateAppCommand, *app.App]
	SetAllowedOrigins usecase.Command[command.SetAllowedOriginsCommand, *app.App]
	SetEmailLinks     usecase.Command[command.SetEmailLinksCommand, *app.App]
	CreateSecretKey   usecase.Command[command.CreateSecretKeyCommand, command.CreatedSecretKey]
	RevokeSecretKey   usecase.Command[command.RevokeSecretKeyCommand, *app.SecretKey]
}

type QueryBus struct {
	GetApp                usecase.Query[query.GetAppQuery, *app.App]
	ListApps              usecase.Query[query.ListAppsQuery, []*app.App]
	ListSecretKeys        usecase.Query[query.ListSecretKeysQuery, []*app.SecretKey]
	AuthenticateSecretKey usecase.Query[query.AuthenticateSecretKeyQuery, *app.App]
	CheckOrigin           usecase.Query[query.CheckOriginQuery, bool]
}
