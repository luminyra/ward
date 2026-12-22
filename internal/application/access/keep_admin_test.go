package access_test

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/domain/user"
)

type holders map[uuid.UUID][]string

func (h holders) LockAppRoles(context.Context, uuid.UUID) (map[uuid.UUID][]string, error) {
	return h, nil
}

func TestKeepLastAdministrator(t *testing.T) {
	console, root, ada := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	admin, editor := []string{"ward.admin"}, []string{"editor"}
	for name, tc := range map[string]struct {
		held []string
		all  holders
		want error
	}{
		"the last one":            {admin, holders{root: admin, ada: editor}, user.ErrLastAdmin},
		"another is left":         {admin, holders{root: admin, ada: admin}, nil},
		"no administrator":        {editor, nil, nil},
		"one who may not sign in": {admin, holders{ada: editor}, nil},
	} {
		admins := access.Admins{AppID: console, Holding: admin, Holders: tc.all,
			Roles: appRoles(func(uuid.UUID, uuid.UUID) ([]string, error) { return tc.held, nil })}
		if err := admins.Keep(t.Context(), root); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
