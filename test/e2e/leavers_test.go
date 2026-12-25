//go:build integration

package e2e

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/ward/sdk/leavers"
)

// A service that heard of no deletion asks ward whom of its users and machines
// it deleted: not those who are disabled, and not with another app's key.
func TestLeavers(t *testing.T) {
	h := start(t)
	call := func(path, body string) map[string]any {
		t.Helper()
		r := h.c.do("POST", path, admin(), body)
		if r.status != http.StatusOK {
			t.Fatalf("%s: %d %v", path, r.status, r.body)
		}
		return r.body
	}
	type app struct{ id, key string }
	newApp := func(name string) app {
		id := call("/v1/apps", `{"name":"`+name+`"}`)["appId"].(string)
		return app{id, call("/v1/apps/"+id+"/secretKeys", "{}")["secret"].(string)}
	}
	shop, other := newApp("Shop"), newApp("Other")
	user := func(name string) string {
		return call("/v1/apps/"+shop.id+"/users", `{"username":"`+name+`","passwordHash":"`+bcryptOf(t)+`"}`)["userId"].(string)
	}
	backend := map[string]string{"Authorization": "Bearer " + shop.key}
	machine := func() string {
		r := h.c.do("POST", "/v1/machines", backend, `{"kind":"agent","displayName":"Helper"}`)
		if r.status != http.StatusOK {
			t.Fatalf("machine: %d %v", r.status, r.body)
		}
		return r.body["machineId"].(string)
	}
	ada, bob, carol, busy, idle := user("ada"), user("bob"), user("carol"), machine(), machine()
	call("/v1/apps/"+shop.id+"/users/"+bob+":disable", "{}")
	call("/v1/apps/"+shop.id+"/users/"+carol+":delete", "{}")
	if r := h.c.do("POST", "/v1/machines/"+idle+":delete", backend, "{}"); r.status != http.StatusOK {
		t.Fatalf("delete a machine: %d %v", r.status, r.body)
	}

	known := []string{ada, bob, carol, busy, idle}
	var deleted []string
	var out strings.Builder
	sweep := leavers.Sweep{
		Ward: h.c.base, App: shop.id, Key: shop.key, Yes: true, Out: &out,
		Known:    func(context.Context) ([]string, error) { return slices.Clone(known), nil },
		Describe: func(context.Context, string) (string, error) { return "a word", nil },
		Delete: func(_ context.Context, id string) (string, error) {
			deleted = append(deleted, id)
			return "a word", nil
		},
	}
	wrong := sweep
	wrong.Key = other.key
	if err := wrong.Run(t.Context()); !errors.Is(err, leavers.ErrKey) || len(deleted) != 0 {
		t.Fatalf("another app's key: %v, deleted %v", err, deleted)
	}
	wrong.Key = "sk_nobodys"
	if err := wrong.Run(t.Context()); !errors.Is(err, leavers.ErrKey) || len(deleted) != 0 {
		t.Fatalf("nobody's key: %v, deleted %v", err, deleted)
	}
	if err := sweep.Run(t.Context()); err != nil || !slices.Equal(deleted, []string{carol, idle}) {
		t.Fatalf("%v, deleted %v of %v:\n%s", err, deleted, known, &out)
	}
	known, deleted = []string{carol, idle}, nil
	if err := sweep.Run(t.Context()); !errors.Is(err, leavers.ErrNobody) || len(deleted) != 0 {
		t.Fatalf("nobody left: %v, deleted %v", err, deleted)
	}
}
