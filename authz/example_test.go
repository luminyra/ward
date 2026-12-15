package authz_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/luminyra/ward/authz"
)

// A consumer such as Coffer asks Ward before every operation and proceeds
// only on allow. The stand-in server answers like Ward for a live grant
// that covers repository 123 and nothing else.
func ExampleClient_Check() {
	ward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q authz.Check
		_ = json.NewDecoder(r.Body).Decode(&q)
		d := authz.Decision{ID: "0193f0c2-0000-7000-8000-000000000001", Version: 1, Effect: authz.Deny, Reason: "scope_mismatch"}
		if r.Header.Get("Authorization") == "Bearer agent-token" && q.Repository == "123" {
			d.Effect, d.Reason = authz.Allow, "delegated"
		}
		_ = json.NewEncoder(w).Encode(d)
	}))
	defer ward.Close()

	client, err := authz.NewClient(ward.URL)
	if err != nil {
		panic(err)
	}
	for _, repository := range []string{"123", "124"} {
		d, err := client.Check(context.Background(), "agent-token", authz.Check{
			GrantID:    "0193f0c2-0000-7000-8000-0000000000aa",
			Target:     "coffer",
			Resource:   "0193f0c2-0000-7000-8000-0000000000bb",
			Action:     authz.Issues,
			Repository: repository,
		})
		if err != nil {
			// authz.ErrUnavailable included: never fall back to allow.
			fmt.Println(repository, "stop:", err)
			continue
		}
		fmt.Println(repository, d.Effect, d.Reason)
	}
	// Output:
	// 123 allow delegated
	// 124 deny scope_mismatch
}
