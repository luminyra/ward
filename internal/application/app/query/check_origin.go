package query

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// CheckOriginQuery checks a browser Origin header. With the zero AppID it
// asks whether any app allows the origin, which is all a CORS preflight can
// tell.
type CheckOriginQuery struct {
	AppID  uuid.UUID
	Origin string
}

// CheckOriginHandler answers CheckOriginQuery.
type CheckOriginHandler struct{ apps ReadModel }

// NewCheckOriginHandler returns a CheckOriginHandler.
func NewCheckOriginHandler(apps ReadModel) *CheckOriginHandler {
	return &CheckOriginHandler{apps: apps}
}

// Handle refuses malformed origins without a lookup. Browsers send origins
// already normalized, so anything else is refused too.
func (h *CheckOriginHandler) Handle(ctx context.Context, q CheckOriginQuery) (bool, error) {
	origin, err := app.ParseOrigin(q.Origin)
	if err != nil || string(origin) != q.Origin {
		return false, nil //nolint:nilerr // a malformed origin is simply not allowed
	}
	return h.apps.OriginAllowed(ctx, q.AppID, origin)
}
