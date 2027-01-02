package oauth_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/oauth"
)

const local = "http://localhost:3118/callback"

func TestNewClient(t *testing.T) {
	for name, want := range map[string]string{
		"Claude Code (deck)":          "Claude Code (deck)",
		"":                            "MCP client",
		"\u202e\u0000":                "MCP client",
		"  two\n\tlines ":             "two lines",
		"Deck\u202e\u200b (verified)": "Deck (verified)",
		strings.Repeat("长", 101):      strings.Repeat("长", 100),
		"<b>bold</b>":                 "<b>bold</b>",
	} {
		c, err := oauth.NewClient(name, []string{local}, time.Now())
		if err != nil || c.Name != want {
			t.Errorf("%q is called %q, %v", name, c.Name, err)
		}
	}
	for _, uris := range [][]string{nil, {local, "http://localhost/" + strings.Repeat("x", 500)}} {
		if _, err := oauth.NewClient("x", uris, time.Now()); !errors.Is(err, oauth.ErrInvalidRedirect) {
			t.Errorf("%d redirect URIs: %v", len(uris), err)
		}
	}
}

func TestParseClientID(t *testing.T) {
	c, err := oauth.NewClient("x", []string{local}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if id, err := oauth.ParseClientID(c.PublicID()); err != nil || id != c.ID {
		t.Fatalf("got %v, %v", id, err)
	}
	for _, s := range []string{"", "mcp_", c.ID.String(), "mcp_" + strings.ToUpper(c.ID.String()), c.PublicID() + "x", "app_" + c.ID.String()} {
		if _, err := oauth.ParseClientID(s); !errors.Is(err, oauth.ErrUnknownClient) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestCanonicalResource(t *testing.T) {
	for s, want := range map[string]string{
		"https://deck.example.com/mcp":         "https://deck.example.com/mcp",
		"HTTPS://Deck.Example.com:443/mcp":     "https://deck.example.com/mcp",
		"https://deck.example.com:8443/mcp":    "https://deck.example.com:8443/mcp",
		"https://deck.example.com/":            "https://deck.example.com",
		"https://deck.example.com":             "https://deck.example.com",
		"http://[::1]:80/mcp":                  "http://[::1]/mcp",
		"https://deck.example.com/mcp/":        "https://deck.example.com/mcp/",
		"https://deck.example.com/MCP?a=B":     "https://deck.example.com/MCP?a=B",
		"":                                     "",
		"deck.example.com/mcp":                 "",
		"https:///mcp":                         "",
		"https://deck.example.com/mcp#x":       "",
		"https://deck.example.com/mcp#":        "",
		"https://someone@deck.example.com/mcp": "",
		"ftp://deck.example.com/mcp":           "",
		"https://deck.example.com/a b":         "",
	} {
		if got, ok := oauth.CanonicalResource(s); got != want || ok != (want != "") {
			t.Errorf("%q is %q, %t; want %q", s, got, ok, want)
		}
	}
	for s, want := range map[string]bool{
		"https://deck.example.com/mcp": true, "http://localhost:3000/mcp": true, "http://deck.localhost/mcp": true, "http://127.0.0.1/mcp": true,
		"http://deck.example.com/mcp": false, "http://10.0.0.5/mcp": false, "": false,
	} {
		if got := oauth.IsResource(s); got != want {
			t.Errorf("IsResource(%q) = %t", s, got)
		}
	}
}

func TestCodeIssuedTo(t *testing.T) {
	client, other := uuid.New(), uuid.New()
	const resource = "https://deck.example.com/mcp"
	its, _ := oauth.NewCode(oauth.Grant{ClientID: client, Resource: resource}, time.Now())
	apps, _ := oauth.NewCode(oauth.Grant{}, time.Now())
	for name, tc := range map[string]struct {
		code     *oauth.Code
		client   uuid.UUID
		resource string
		want     error
	}{
		"its own":          {its, client, resource, nil},
		"no resource":      {its, client, "", nil},
		"another resource": {its, client, resource + "/ward", oauth.ErrInvalidTarget},
		"another client":   {its, other, resource, oauth.ErrInvalidGrant},
		"an app":           {its, uuid.UUID{}, "", oauth.ErrInvalidGrant},
		"an app's":         {apps, uuid.UUID{}, "", nil},
		"an app's, taken":  {apps, client, resource, oauth.ErrInvalidGrant},
	} {
		if err := tc.code.IssuedTo(tc.client, tc.resource); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
