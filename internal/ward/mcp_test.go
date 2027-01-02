package ward

import (
	"maps"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
)

func TestMCPConfig(t *testing.T) {
	const shop = "0193f5a0-0000-7000-8000-000000000001"
	cfg, err := load(t, testTOML(t, "", `
[mcp]
redirect_uris = ["https://claude.ai/api/mcp/auth_callback"]
[[mcp.resources]]
url = "https://Deck.example.com/mcp"
app = ""
[[mcp.resources]]
url = "https://deck.example.com/mcp/shop"
app = "`+shop+`"
`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.MCP.resources(cfg.Console)
	if err != nil {
		t.Fatal(err)
	}
	id, err := app.ParseID(shop)
	if err != nil {
		t.Fatal(err)
	}
	if want := (oauth.Resources{"https://deck.example.com/mcp": app.ConsoleID, "https://deck.example.com/mcp/shop": id}); !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// The console's may be another.
	if got, err := cfg.MCP.resources(ConsoleConfig{App: shop}); err != nil || got["https://deck.example.com/mcp"] != id {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := testConfig(t).MCP.resources(ConsoleConfig{}); err != nil || len(got) != 0 {
		t.Errorf("by default: %v, %v", got, err)
	}

	for doc, want := range map[string]string{
		"redirect_uris = [\"http://claude.ai/callback\"]":                           "mcp.redirect_uris[0]",
		"redirect_uris = [\"https://claude.ai/callback#x\"]":                        "mcp.redirect_uris[0]",
		"redirect_uris = [\"https://*.claude.ai/callback\", \"https:///callback\"]": "mcp.redirect_uris[1]",
		"[[mcp.resources]]\nurl = \"http://deck.example.com/mcp\"":                  "mcp.resources[0].url",
		"[[mcp.resources]]\nurl = \"\"":                                             "mcp.resources[0].url",
		"[[mcp.resources]]\nurl = \"https://deck.example.com/mcp\"\napp = \"shop\"": "mcp.resources[0].app",
		"[[mcp.resources]]\nurl = \"https://deck.example.com/mcp\"\n[[mcp.resources]]\nurl = \"https://deck.example.com:443/mcp\"\napp = \"" + shop + "\"": "must each have a url of its own",
	} {
		if _, err := load(t, testTOML(t, "", "\n[mcp]\n"+doc+"\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", doc, err)
		}
	}
}
