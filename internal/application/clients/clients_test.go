package clients_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/clients"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/pkg/clock"
)

const web = "https://claude.ai/api/mcp/auth_callback"

type store struct {
	oauth.ClientRepository
	kept map[uuid.UUID]*oauth.Client
	full bool
}

var errFull = errors.New("over the limit")

func (s *store) Add(_ context.Context, c *oauth.Client) error { s.kept[c.ID] = c; return nil }

func (s *store) Get(_ context.Context, id uuid.UUID) (*oauth.Client, error) {
	if c, ok := s.kept[id]; ok {
		return c, nil
	}
	return nil, oauth.ErrUnknownClient
}

func (s *store) AllowRegistration(context.Context) error {
	if s.full {
		return errFull
	}
	return nil
}

func TestRegister(t *testing.T) {
	kept := &store{kept: map[uuid.UUID]*oauth.Client{}}
	s := &clients.Service{Clients: kept, Throttle: kept, RedirectURIs: []string{web}, Clock: clock.Fixed(time.Now())}
	for name, tc := range map[string]struct{ asked, want []string }{
		"a loopback name":        {[]string{"http://localhost:3118/callback"}, []string{"http://localhost:3118/callback"}},
		"loopback addresses":     {[]string{"http://127.0.0.1/cb", "http://[::1]:9/cb"}, []string{"http://127.0.0.1/cb", "http://[::1]:9/cb"}},
		"a configured one":       {[]string{web}, []string{web}},
		"some that are not":      {[]string{"https://vscode.dev/redirect", "http://127.0.0.1:33418/"}, []string{"http://127.0.0.1:33418/"}},
		"none":                   {nil, nil},
		"another site":           {[]string{"https://evil.test/callback"}, nil},
		"another path":           {[]string{web + "/x"}, nil},
		"another query":          {[]string{web + "?x=1"}, nil},
		"plain http":             {[]string{"http://claude.ai/api/mcp/auth_callback"}, nil},
		"a loopback https":       {[]string{"https://localhost/callback"}, nil},
		"a name below localhost": {[]string{"http://evil.localhost/callback"}, nil},
		"a lookalike":            {[]string{"http://localhost.evil.test/callback", "http://127.0.0.1.evil.test/"}, nil},
		"credentials":            {[]string{"http://localhost@evil.test/", "http://evil@localhost/"}, nil},
		"a fragment":             {[]string{"http://localhost/callback#x"}, nil},
		"a scheme":               {[]string{"com.example.app:/callback", "cursor://callback", "javascript:alert(1)"}, nil},
		"too many":               {slices.Repeat([]string{"http://localhost/callback"}, 21), nil},
	} {
		c, err := s.Register(t.Context(), "x", tc.asked)
		if tc.want == nil {
			if !errors.Is(err, oauth.ErrInvalidRedirect) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || !slices.Equal(c.RedirectURIs, tc.want) {
			t.Errorf("%s: %+v, %v", name, c, err)
		}
	}
	kept.full = true
	if _, err := s.Register(t.Context(), "x", []string{web}); !errors.Is(err, errFull) {
		t.Errorf("over the limit: %v", err)
	}
}

func TestAllowsRedirect(t *testing.T) {
	kept := &store{kept: map[uuid.UUID]*oauth.Client{}}
	s := &clients.Service{Clients: kept, Throttle: kept, RedirectURIs: []string{web}, Clock: clock.Fixed(time.Now())}
	made, err := s.Register(t.Context(), "x", []string{"http://localhost:3118/callback", web})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Find(t.Context(), made.PublicID())
	if err != nil || c.ID != made.ID {
		t.Fatalf("got %+v, %v", c, err)
	}
	for _, unknown := range []string{"", made.ID.String(), oauth.ClientPrefix + uuid.New().String()} {
		if _, err := s.Find(t.Context(), unknown); !errors.Is(err, oauth.ErrUnknownClient) {
			t.Errorf("%q: %v", unknown, err)
		}
	}
	for uri, want := range map[string]bool{
		"http://localhost:3118/callback":  true,
		"http://localhost:50123/callback": true,
		"http://localhost/callback":       true,
		web:                               true,
		"http://127.0.0.1:3118/callback":  false,
		"http://localhost:3118/other":     false,
		"http://localhost:3118/callback?": false,
		"https://localhost:3118/callback": false,
		"https://evil.test/callback":      false,
		"":                                false,
	} {
		if got := s.AllowsRedirect(c, uri); got != want {
			t.Errorf("%q: %t", uri, got)
		}
	}
	// What the operator takes out of the configuration works no more.
	s.RedirectURIs = nil
	if s.AllowsRedirect(c, web) {
		t.Error("an address that is configured no more")
	}
}
