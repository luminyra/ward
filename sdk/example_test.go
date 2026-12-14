package sdk_test

import (
	"context"
	"log"
	"net/http"

	"github.com/luminyra/ward/api/event"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/sdk"
)

func ExampleNewVerifier() {
	verifier, err := sdk.NewVerifier("https://auth.example.com", "the-app-id")
	if err != nil {
		log.Print(err)
		return
	}
	orders := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, _ := sdk.FromContext(r.Context())
		_, _ = w.Write([]byte("the orders of " + who.UserID))
	})
	// Requests without a valid token get 401.
	http.Handle("GET /orders", verifier.HTTP(orders))
}

func ExampleWebhook() {
	handler, err := sdk.Webhook{
		Secret: "whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0",
		User: func(_ context.Context, m event.Message[event.UserData]) error {
			log.Printf("%s: %s", m.Type, m.Data.User.UserID)
			return nil
		},
		SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error {
			log.Printf("close the connections of session %s: %s", m.Data.SessionID, m.Data.Reason)
			return nil
		},
	}.Handler()
	if err != nil {
		log.Print(err)
		return
	}
	http.Handle("/hooks/ward", handler)
}

func ExampleDial() {
	client, err := sdk.Dial(sdk.ClientConfig{Address: "ward.internal:9090", SecretKey: "sk_...", Insecure: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	// The end user's address and User-Agent, from the request being served.
	ctx := sdk.ForEndUser(context.Background(), "203.0.113.7", "Mozilla/5.0")
	user, err := client.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: "the-user-id"})
	if err != nil {
		log.Print(err)
		return
	}
	log.Print(user.GetEmail())
}
