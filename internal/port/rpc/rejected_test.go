package rpc

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
)

// answering answers every token with err, and counts the questions.
type answering struct {
	asked *int
	err   error
}

func (c answering) Authenticate(context.Context, string, func(uuid.UUID) error) (session.Identity, error) {
	*c.asked++
	return session.Identity{}, c.err
}

func TestRememberRejections(t *testing.T) {
	for name, tc := range map[string]struct {
		err   error
		asked int
	}{
		"rejected": {session.ErrInvalidAccessToken, 1},
		"accepted": {nil, 2},
		"failed":   {errors.New("database down"), 2},
	} {
		asked := 0
		users, err := RememberRejections(answering{&asked, tc.err}, 10)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := users.Authenticate(t.Context(), "a.b.c", nil); !errors.Is(err, tc.err) {
				t.Errorf("%s: got %v", name, err)
			}
		}
		if asked != tc.asked {
			t.Errorf("%s: asked %d times", name, asked)
		}
		if _, _ = users.Authenticate(t.Context(), "d.e.f", nil); asked != tc.asked+1 {
			t.Errorf("%s: another token was not asked about", name)
		}
	}
	if _, err := RememberRejections(answering{}, 0); err == nil {
		t.Fatal("a cache of no size was built")
	}
}
