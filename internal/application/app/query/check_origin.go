package query

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// CheckOriginQuery checks a browser Origin header. With an empty AppID it
// asks whether any app allows the origin, which is all a CORS preflight can
// tell.
type CheckOriginQuery struct {
	AppID  string
	Origin string
}

type CheckOriginHandler struct{ apps ReadModel }

func NewCheckOriginHandler(apps ReadModel) *CheckOriginHandler {
	return &CheckOriginHandler{apps: apps}
}

// Handle refuses malformed origins and app IDs without a lookup. Browsers
// send origins already normalized, so anything else is refused too.
func (h *CheckOriginHandler) Handle(ctx context.Context, q CheckOriginQuery) (bool, error) {
	origin, err := app.ParseOrigin(q.Origin)
	if err != nil || string(origin) != q.Origin {
		return false, nil
	}
	var id uuid.UUID
	if q.AppID != "" {
		if id, err = app.ParseID(q.AppID); err != nil {
			return false, nil
		}
	}
	return h.apps.OriginAllowed(ctx, id, origin)
}
