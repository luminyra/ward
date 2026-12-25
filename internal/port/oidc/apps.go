package oidc

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/port/rpc"
)

const (
	appsPath = "/oauth2/apps"
	// iconPath names an icon by its content, so that it may be kept for good.
	iconPath = appsPath + "/{app}/icon/{digest}/{file}"
	// iconSize is the size that URLs of icons are given in.
	iconSize = 128
	// maxApps is how many apps one request may ask about.
	maxApps = 50
)

// Icons finds the images of apps' icons, as app.IconRepository does: Image may
// still find one that is gone, and Stored may not.
type Icons interface {
	Image(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error)
	Stored(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error)
}

// IconURL returns the URL, below ward's public one, of the app's icon, or an
// empty string for an app without one.
func IconURL(issuer string, a *app.App) string {
	if a.Icon() == "" {
		return ""
	}
	return strings.TrimSuffix(issuer, "/") + appsPath + "/" + a.ID().String() + "/icon/" + a.Icon() + "/" + strconv.Itoa(iconSize) + ".png"
}

// profile is what anyone may know of an app whose ID they have.
type profile struct {
	AppID   string `json:"app_id"`
	Name    string `json:"name"`
	IconURL string `json:"icon_url"`
}

// profiles tells the names and icons of the apps that the query asks about,
// in its order and without the IDs that are no app's. It has no way to list
// apps: IDs are random, and whoever signs in to an app has its ID.
func (p *Provider) profiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	ids := r.URL.Query()["app_id"]
	if len(ids) == 0 || len(ids) > maxApps {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Ask about 1 to "+strconv.Itoa(maxApps)+" apps, each with an app_id parameter.")
		return
	}
	found, seen := []profile{}, map[string]bool{}
	for _, id := range ids {
		a, err := p.client(r.Context(), id)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if a == nil || seen[a.ID().String()] {
			continue
		}
		seen[a.ID().String()] = true
		found = append(found, profile{AppID: a.ID().String(), Name: a.Name(), IconURL: IconURL(p.issuer, a)})
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	writeJSON(w, http.StatusOK, map[string]any{"apps": found})
}

// icon serves the image of an icon. The URL of one that was replaced leads to
// the one in its place, for the pages that still have it.
func (p *Provider) icon(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	// An image and nothing else, wherever it is opened, which other sites may
	// show.
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
	header.Set("Cross-Origin-Resource-Policy", "cross-origin")
	name, isPNG := strings.CutSuffix(r.PathValue("file"), ".png")
	size, err := strconv.Atoi(name)
	if err != nil || !isPNG || strconv.Itoa(size) != name || !app.IconSize(size) {
		p.noIcon(w)
		return
	}
	digest := r.PathValue("digest")
	// Counted ahead of any query, unless it is known to be there: a page shows
	// many icons at once.
	if !p.knownIcon(r.PathValue("app"), digest) && !rpc.Allowed(r.Context(), p.Clients) {
		tooMany(w)
		return
	}
	a, err := p.client(r.Context(), r.PathValue("app"))
	if err != nil {
		p.fail(w, r, err)
		return
	}
	current := a != nil && a.Icon() != "" && a.Icon() == digest
	if a == nil {
		p.noIcon(w)
		return
	}
	// Any digest is looked for, since this instance may not have heard yet of
	// an icon that was set at another one.
	find := p.Icons.Image
	if !current {
		find = p.Icons.Stored
	}
	image, err := find(r.Context(), a.ID(), digest, size)
	switch {
	case errors.Is(err, app.ErrNoIcon) && !current && a.Icon() != "":
		http.Redirect(w, r, iconIn(IconURL(p.issuer, a), name), http.StatusTemporaryRedirect)
		return
	case errors.Is(err, app.ErrNoIcon):
		p.noIcon(w)
		return
	case err != nil:
		p.fail(w, r, err)
		return
	}
	header.Set("Cache-Control", "public, max-age=31536000, immutable")
	header.Set("Content-Type", "image/png")
	header.Set("Content-Length", strconv.Itoa(len(image)))
	_, _ = w.Write(image)
}

// knownIcon reports whether an app in the cache has the icon.
func (p *Provider) knownIcon(id, digest string) bool {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return false
	}
	a, ok := p.Apps.CachedApp(parsed)
	return ok && a.Icon() != "" && a.Icon() == digest
}

func (p *Provider) noIcon(w http.ResponseWriter) {
	http.Error(w, "No such icon.", http.StatusNotFound)
}

// iconIn is the URL of the same icon in another size.
func iconIn(url, size string) string {
	return strings.TrimSuffix(url, "/"+strconv.Itoa(iconSize)+".png") + "/" + size + ".png"
}

// appMark stands for the app that a page is about, as in the consoles: its
// icon, or the letters of its name on a tint of its own.
type appMark struct {
	// Icon is the URL of the icon, and Set the same in each size, for the
	// browser to pick from; both are empty without one.
	Icon, Set string
	Letters   string
	Tint      int
}

// mark finds the mark of the app with the ID. A page is no worse without its
// icon, so an app that cannot be read has none.
func (p *Provider) mark(ctx context.Context, id, name string) *appMark {
	if name == "" {
		return nil
	}
	m := &appMark{Letters: initials(name), Tint: tintOf(id)}
	if a, err := p.client(ctx, id); err == nil && a != nil && a.Icon() != "" {
		m.Icon = IconURL(p.issuer, a)
		set := make([]string, len(app.IconSizes))
		for i, size := range app.IconSizes {
			set[i] = iconIn(m.Icon, strconv.Itoa(size)) + " " + strconv.Itoa(size) + "w"
		}
		m.Set = strings.Join(set, ", ")
	}
	return m
}

var wordBreaks = regexp.MustCompile(`[\s._-]+`)

// initials and tintOf are those of @luminyra/console's lib/avatar, so that an
// app looks here as it does in the consoles.
func initials(name string) string {
	words := slices.DeleteFunc(wordBreaks.Split(name, -1), func(w string) bool { return w == "" })
	var letters []rune
	for _, word := range words[:min(len(words), 2)] {
		letters = append(letters, unicode.ToUpper([]rune(word)[0]))
	}
	if len(letters) == 0 {
		return "?"
	}
	return string(letters)
}

func tintOf(key string) int {
	h := uint32(7)
	for _, r := range key {
		h = h*31 + uint32(r) //nolint:gosec // The keys are IDs, in ASCII.
	}
	return int(h%8) + 1
}
