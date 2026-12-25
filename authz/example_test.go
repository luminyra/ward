package authz_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/luminyra/ward/authz"
)

// A consumer such as Atoll asks Ward who holds the token before it lets them
// do something, and decides by the answer. The stand-in server answers like
// Ward for one good token.
func ExampleClient_Principals() {
	ward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"caller":{"id":"machine_0193f0c2-0000-7000-8000-0000000000cc","kind":"machine","active":true,"agent":true,"builder":true},"principals":{}}`)
	}))
	defer ward.Close()

	client, err := authz.NewClient(ward.URL)
	if err != nil {
		panic(err)
	}
	for _, token := range []string{"good-token", "bad-token"} {
		p, err := client.Principals(context.Background(), token)
		switch {
		case errors.Is(err, authz.ErrDenied):
			fmt.Println(token, "is not good")
		case err != nil:
			// authz.ErrUnavailable: stop, and never go on without an answer.
			fmt.Println(token, "stop:", err)
		default:
			fmt.Println(token, "is a", p.Caller.Kind, "that may create sandboxes:", p.Caller.Builder)
		}
	}
	// Output:
	// good-token is a machine that may create sandboxes: true
	// bad-token is not good
}
