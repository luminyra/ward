package ward

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// AppProfile is what ward tells anyone of an app whose ID they have: how to
// show it.
type AppProfile struct {
	AppID string `json:"app_id"`
	Name  string `json:"name"`
	// IconURL is the app's icon, a square PNG image 128 pixels wide, or empty
	// for an app without one. It ends in /128.png; the same URL with /64.png or
	// /256.png there is the icon in that size. Another icon has another URL.
	IconURL string `json:"icon_url"`
}

// profilesAtOnce is how many apps ward tells of in one request, and
// maxProfiles bounds its answer, in bytes.
const (
	profilesAtOnce = 50
	maxProfiles    = 1 << 20
)

// AppProfiles returns the names and icons of the apps with the IDs, by ID,
// from the ward at issuer. An ID that is no app's is left out. It needs no
// secret key, and ward limits how often one address may ask, so keep the
// answer for a minute or longer, and show an app by its ID while there is
// none. A nil client is http.DefaultClient; ctx bounds the call.
func AppProfiles(ctx context.Context, client *http.Client, issuer string, ids ...string) (map[string]AppProfile, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if issuer == "" {
		return nil, errors.New("ward: the issuer is required")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	found := make(map[string]AppProfile, len(ids))
	for some := range slices.Chunk(ids, profilesAtOnce) {
		all, err := appProfiles(ctx, client, strings.TrimSuffix(issuer, "/")+"/oauth2/apps?"+url.Values{"app_id": some}.Encode())
		if err != nil {
			return nil, fmt.Errorf("ward: the profiles of apps: %w", err)
		}
		for _, p := range all {
			found[p.AppID] = p
		}
	}
	return found, nil
}

func appProfiles(ctx context.Context, client *http.Client, address string) ([]AppProfile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var body struct {
		Apps []AppProfile `json:"apps"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxProfiles)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Apps, nil
}
