// Package query holds the read-only use cases for apps. Queries return
// domain objects; lookups that find nothing return app.ErrNotFound.
package query

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// ReadModel reads apps and keys.
type ReadModel interface {
	AppByID(ctx context.Context, id uuid.UUID) (*app.App, error)
	// AppBySecretKey ignores revoked keys.
	AppBySecretKey(ctx context.Context, digest app.Digest) (*app.App, error)
	// AllApps lists apps oldest first.
	AllApps(ctx context.Context) ([]*app.App, error)
	// SecretKeysOfApp lists keys oldest first, revoked ones included.
	SecretKeysOfApp(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error)
	// OriginAllowed reports whether the app lists origin, or whether any
	// app does when id is the zero UUID.
	OriginAllowed(ctx context.Context, id uuid.UUID, origin app.Origin) (bool, error)
}

// byID treats a malformed ID as an unknown app.
func byID(ctx context.Context, apps ReadModel, appID string) (*app.App, error) {
	id, err := app.ParseID(appID)
	if err != nil {
		return nil, err
	}
	return apps.AppByID(ctx, id)
}
