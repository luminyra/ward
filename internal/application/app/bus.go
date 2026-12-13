// Package app lists the use cases of the app module for the ports that call
// them.
package app

import (
	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/usecase"
)

// CommandBus holds the app commands, which the operator calls to manage
// apps.
type CommandBus struct {
	CreateApp         usecase.CommandWithResult[command.CreateAppCommand, *app.App]
	SetAllowedOrigins usecase.CommandWithResult[command.SetAllowedOriginsCommand, *app.App]
	SetEmailLinks     usecase.CommandWithResult[command.SetEmailLinksCommand, *app.App]
	CreateSecretKey   usecase.CommandWithResult[command.CreateSecretKeyCommand, command.CreatedSecretKey]
	RevokeSecretKey   usecase.CommandWithResult[command.RevokeSecretKeyCommand, *app.SecretKey]
}

// QueryBus holds the app queries: the operator's reads, and the lookups
// that identify callers and check browser origins.
type QueryBus struct {
	GetApp                usecase.Query[query.GetAppQuery, *app.App]
	ListApps              usecase.Query[query.ListAppsQuery, []*app.App]
	ListSecretKeys        usecase.Query[query.ListSecretKeysQuery, []*app.SecretKey]
	AuthenticateSecretKey usecase.Query[query.AuthenticateSecretKeyQuery, *app.App]
	CheckOrigin           usecase.Query[query.CheckOriginQuery, bool]
}
