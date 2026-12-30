package ward

import (
	"reflect"
	"testing"
)

func TestUserFromContext(t *testing.T) {
	ctx := t.Context()
	if _, ok := UserFromContext(ctx); ok {
		t.Fatal("accepted unverified caller")
	}
	for _, id := range []Identity{
		{Username: "missing ID"},
		{UserID: MachinePrefix + "x", Roles: []string{"admin"}},
	} {
		if got, ok := UserFromContext(withIdentity(ctx, id)); ok || !reflect.DeepEqual(got, Identity{}) {
			t.Errorf("expected no user, got %+v, %t", got, ok)
		}
	}
	for _, tc := range []struct {
		id   Identity
		name string
	}{
		{Identity{UserID: "a", Username: "alice", Email: "a@example.com", Roles: []string{"viewer"}}, "alice"},
		{Identity{UserID: "b", Email: "b@example.com"}, "b@example.com"},
		{Identity{UserID: "c"}, ""},
	} {
		got, ok := UserFromContext(withIdentity(ctx, tc.id))
		if !ok || !reflect.DeepEqual(got, tc.id) || got.DisplayName() != tc.name {
			t.Errorf("user %q: got %+v, %t", tc.id.UserID, got, ok)
		}
	}
}
