package ward_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	ward "github.com/luminyra/ward/sdk/go"
)

func TestAppProfiles(t *testing.T) {
	var requests [][]string
	answer := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ids := r.URL.Query()["app_id"]
		requests = append(requests, ids)
		all := []ward.AppProfile{}
		for _, id := range ids {
			if id != "none" {
				all = append(all, ward.AppProfile{AppID: id, Name: "App " + id, IconURL: "https://auth.test/" + id + "/128.png"})
			}
		}
		w.WriteHeader(answer)
		if r.URL.Path == "/oauth2/apps" {
			_ = json.NewEncoder(w).Encode(map[string]any{"apps": all})
		}
	}))
	defer server.Close()

	got, err := ward.AppProfiles(t.Context(), nil, server.URL+"/", "shop", "none", "shop")
	if err != nil || len(got) != 1 || got["shop"] != (ward.AppProfile{AppID: "shop", Name: "App shop", IconURL: "https://auth.test/shop/128.png"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if len(requests) != 1 || len(requests[0]) != 2 {
		t.Fatalf("asked %v", requests)
	}

	requests = nil
	many := make([]string, 120)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	if got, err := ward.AppProfiles(t.Context(), server.Client(), server.URL, many...); err != nil || len(got) != 120 || len(requests) != 3 || len(requests[0]) != 50 {
		t.Fatalf("%d of %d apps in %d requests, %v", len(got), len(many), len(requests), err)
	}
	requests = nil
	if got, err := ward.AppProfiles(t.Context(), nil, server.URL); err != nil || len(got) != 0 || len(requests) != 0 {
		t.Fatalf("no apps: %v, %v", got, err)
	}

	for name, issuer := range map[string]string{"no issuer": "", "no URL": "http://\x7f", "not ward": server.URL + "/elsewhere", "nothing there": "http://127.0.0.1:1"} {
		if _, err := ward.AppProfiles(t.Context(), nil, issuer, "shop"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	answer = http.StatusTooManyRequests
	if _, err := ward.AppProfiles(t.Context(), nil, server.URL, "shop"); err == nil {
		t.Error("over the limit: no error")
	}
}
