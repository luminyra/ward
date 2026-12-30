package ward_test

import (
	"context"
	"log"
	"net/http"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
)

func ExampleNewVerifier() {
	verifier, err := ward.NewVerifier(ward.VerifierConfig{
		Issuer: "https://auth.example.com",
		// A service of several apps accepts the tokens of each.
		Apps: []string{"the-shop-app-id", "the-blog-app-id"},
	})
	if err != nil {
		log.Print(err)
		return
	}
	orders := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, _ := ward.FromContext(r.Context())
		_, _ = w.Write([]byte("the orders of " + who.UserID + " in " + who.AppID))
	})
	// Requests without a valid token get 401.
	http.Handle("GET /orders", verifier.HTTP(orders))
}

func ExampleWebhook() {
	handler, err := ward.Webhook{
		User: func(_ context.Context, m event.Message[event.UserData]) error {
			log.Printf("%s: %s of app %s", m.Type, m.Data.User.UserID, m.Data.AppID)
			return nil
		},
		SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error {
			log.Printf("close the connections of session %s: %s", m.Data.SessionID, m.Data.Reason)
			return nil
		},
		// The secret of a subscription to every app's events, or each app's.
		AppSecrets: map[string][]string{
			"the-shop-app-id": {"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"},
			"the-blog-app-id": {"whsec_YW5vdGhlcmFub3RoZXJhbm90aGVyYW5vdGhlcg=="},
		},
	}.Handler()
	if err != nil {
		log.Print(err)
		return
	}
	http.Handle("/hooks/ward", handler)
}

func ExampleDial() {
	client, err := ward.Dial(ward.ClientConfig{
		Address:    "ward.internal:9090",
		SecretKeys: map[string]string{"the-shop-app-id": "sk_...", "the-blog-app-id": "sk_..."},
		Insecure:   true,
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	shop, err := client.App("the-shop-app-id")
	if err != nil {
		log.Print(err)
		return
	}
	// The end user's address and User-Agent, from the request being served.
	ctx := ward.ForEndUser(context.Background(), "203.0.113.7", "Mozilla/5.0")
	user, err := shop.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: "the-user-id"})
	if err != nil {
		log.Print(err)
		return
	}
	log.Print(user.GetEmail())
}

func ExampleClient_PushTargets() {
	client, err := ward.Dial(ward.ClientConfig{
		Address:    "ward.internal:9090",
		SecretKeys: map[string]string{"the-shop-app-id": "sk_..."},
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = client.Close() }()
	targets, err := client.PushTargets(context.Background(), "the-shop-app-id", "the-user-id")
	if err != nil {
		log.Print(err)
		return
	}
	for _, t := range targets {
		log.Printf("push to %s by %s", t.Device.Name, t.Provider)
		// When the provider says the token is gone:
		_ = client.UnregisterPushToken(context.Background(), "the-shop-app-id", t.Provider, t.Token)
	}
}
