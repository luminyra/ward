package leavers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Why a sweep did not do all it was asked to. Each matches [ErrIncomplete],
// for which a command ends with 1.
var (
	ErrIncomplete = errors.New("not everything was settled")
	// ErrKey says that ward does not take the key as one of the app's.
	ErrKey = fmt.Errorf("%w: ward does not take the secret key as one of the app's", ErrIncomplete)
	// ErrFullKey says that the key can do more than read. It matches ErrKey.
	ErrFullKey = fmt.Errorf("%w that only read: it takes one that starts with rk_", ErrKey)
	// ErrNobody says that ward knows none of those it was asked about.
	ErrNobody = fmt.Errorf("%w: ward knows nobody of the app, so this may be the wrong ward", ErrIncomplete)
	// ErrOldWard says that somebody whom ward does not have was made after
	// everyone whom it has.
	ErrOldWard = fmt.Errorf("%w: ward does not have those who were made last, as when it runs on old data", ErrIncomplete)
	// ErrUnsettled says that ward's answer about somebody, or about the key,
	// was neither yes nor no.
	ErrUnsettled = fmt.Errorf("%w: ward did not give a clear answer", ErrIncomplete)
)

// State is what ward says of an ID.
type State int

const (
	// Unsettled is an ID about which ward gave no clear answer.
	Unsettled State = iota
	// Present is a user or a machine that ward has.
	Present
	// Deleted is one that ward does not have.
	Deleted
)

// Checker asks ward about the users and machines of one app over HTTP.
type Checker struct {
	// Ward is where ward serves HTTP, such as https://auth.example.com.
	Ward string
	// App is the ID of the app at ward, and Key one of its secret keys: an rk_
	// key, which only reads, is enough.
	App, Key string
	// Client is for a ward behind mutual TLS or service discovery; nil uses
	// http.DefaultTransport. A copy of it is used that follows no redirects,
	// and that gives up after 10 seconds unless Client.Timeout is set.
	Client *http.Client
}

const (
	attempts = 4
	maxWait  = 30 * time.Second
	domain   = "ward.luminyra.dev"
	machine  = "machine_"
	// readerPrefix starts the keys that only read.
	readerPrefix = "rk_"
)

// firstWait is how long to wait before asking a second time; tests cut it.
var firstWait = time.Second

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsID reports whether ward may have made id: a UUID in lower case with
// hyphens, or machine_ and one. Ward reads other spellings of a UUID, too, but
// they are somebody else to a service that compares IDs as text.
func IsID(id string) bool { return uuid.MatchString(strings.TrimPrefix(id, machine)) }

// madeAt returns when ward made id: its IDs are UUIDs of version 7, which begin
// with the time in milliseconds. It returns the zero time for any other.
func madeAt(id string) time.Time {
	id = strings.TrimPrefix(id, machine)
	if id[14] != '7' {
		return time.Time{}
	}
	ms, err := strconv.ParseInt(id[:8]+id[9:13], 16, 64)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// Confirm asks ward whether the key is one of the app's. The error matches
// [ErrKey] when it is not, and [ErrUnsettled] when ward did not say.
func (c Checker) Confirm(ctx context.Context) error {
	_, err := c.ConfirmAccess(ctx)
	return err
}

// ConfirmAccess confirms the key as [Checker.Confirm] does and reports whether
// it only reads. Both decisions come from the same answer from ward.
func (c Checker) ConfirmAccess(ctx context.Context) (readOnly bool, err error) {
	if err := c.validate(); err != nil {
		return false, err
	}
	if strings.HasPrefix(c.Key, readerPrefix) {
		return c.readerAccess(ctx)
	}
	// Ward authenticates the app before it looks at the token, which is none.
	form := url.Values{"client_id": {c.App}, "client_secret": {c.Key}, "token": {"none"}}
	code, body, err := c.ask(ctx, http.MethodPost, "/oauth2/revoke", form.Encode())
	if err != nil {
		return false, fmt.Errorf("%w about the key: %w", ErrUnsettled, err)
	}
	var problem struct{ Error string }
	switch {
	case code == http.StatusOK:
		return false, nil
	case code == http.StatusUnauthorized && json.Unmarshal(body, &problem) == nil && problem.Error == "invalid_client":
		return false, fmt.Errorf("%w %q", ErrKey, c.App)
	}
	return false, fmt.Errorf("%w about the key: HTTP %d", ErrUnsettled, code)
}

// ConfirmReader is Confirm for a service that wants a key which only reads, as
// that is all it does with it: ward has to say that this one does. The error of
// any other of the app's keys matches [ErrFullKey]; a full key, sk_, is refused
// without being sent.
func (c Checker) ConfirmReader(ctx context.Context) error {
	if err := c.validate(); err != nil {
		return err
	}
	if !strings.HasPrefix(c.Key, readerPrefix) {
		return fmt.Errorf("%w: %q", ErrFullKey, c.App)
	}
	readOnly, err := c.readerAccess(ctx)
	if err == nil && !readOnly {
		return fmt.Errorf("%w: %q", ErrFullKey, c.App)
	}
	return err
}

// readerAccess asks ward what the key is. One that only reads authenticates no
// app at the OAuth endpoints.
func (c Checker) readerAccess(ctx context.Context) (bool, error) {
	code, body, err := c.ask(ctx, http.MethodGet, "/v1/access/key", "")
	if err != nil {
		return false, fmt.Errorf("%w about the key: %w", ErrUnsettled, err)
	}
	var key struct {
		AppID    string
		ReadOnly bool
	}
	if code == http.StatusOK && json.Unmarshal(body, &key) != nil {
		return false, fmt.Errorf("%w about the key: invalid response", ErrUnsettled)
	}
	switch {
	case code == http.StatusOK && key.AppID == c.App:
		return key.ReadOnly, nil
	case code == http.StatusOK && key.AppID != "", code == http.StatusUnauthorized:
		return false, fmt.Errorf("%w %q", ErrKey, c.App)
	}
	return false, fmt.Errorf("%w about the key: HTTP %d", ErrUnsettled, code)
}

// Look asks ward about a user or a machine. The error, which matches
// [ErrUnsettled], says why the state is Unsettled. Call [Checker.Confirm]
// first: to the key of another app everybody is deleted.
func (c Checker) Look(ctx context.Context, id string) (State, error) {
	if err := c.validate(); err != nil {
		return Unsettled, err
	}
	if !IsID(id) {
		return Unsettled, fmt.Errorf("%w: %q is not an ID of ward's", ErrUnsettled, id)
	}
	path, reason := "/v1/users/", "USER_NOT_FOUND"
	if strings.HasPrefix(id, machine) {
		path, reason = "/v1/machines/", "MACHINE_NOT_FOUND"
	}
	code, body, err := c.ask(ctx, http.MethodGet, path+id, "")
	if err != nil {
		return Unsettled, fmt.Errorf("%w: %w", ErrUnsettled, err)
	}
	switch code {
	case http.StatusOK:
		return Present, nil
	case http.StatusNotFound:
		var problem struct {
			Details []struct{ Reason, Domain string }
		}
		if json.Unmarshal(body, &problem) == nil {
			for _, d := range problem.Details {
				if d.Domain == domain && d.Reason == reason {
					return Deleted, nil
				}
			}
		}
		return Unsettled, fmt.Errorf("%w: HTTP 404 without ward's reason %s", ErrUnsettled, reason)
	}
	return Unsettled, fmt.Errorf("%w: HTTP %d", ErrUnsettled, code)
}

func (c Checker) validate() error {
	u, err := url.Parse(c.Ward)
	switch {
	case err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return fmt.Errorf("%w: ward's address must be an http or https URL", ErrUsage)
	case c.App == "":
		return fmt.Errorf("%w: name an app", ErrUsage)
	case c.Key == "":
		return fmt.Errorf("%w: there is no ward secret key of the app %q", ErrUsage, c.App)
	}
	return nil
}

// ask sends a request, a form when there is one, and again when ward is busy.
func (c Checker) ask(ctx context.Context, method, path, form string) (int, []byte, error) {
	client := http.Client{}
	if c.Client != nil {
		client = *c.Client
	}
	client.Timeout = cmp.Or(client.Timeout, 10*time.Second)
	// Where a redirect leads is not ward, and must not see the key.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for try := 1; ; try++ {
		r, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.Ward, "/")+path, strings.NewReader(form))
		if err != nil {
			return 0, nil, err
		}
		if form != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			r.Header.Set("Authorization", "Bearer "+c.Key)
		}
		resp, err := client.Do(r)
		if err != nil {
			return 0, nil, err
		}
		body, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, 64<<10))
		_ = resp.Body.Close()
		if err != nil {
			return 0, nil, err
		}
		busy := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable
		if !busy || try == attempts {
			return resp.StatusCode, body, nil
		}
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-time.After(wait(resp.Header.Get("Retry-After"), firstWait<<(try-1))):
		}
	}
}

// wait is how long Retry-After asks to wait, or else, within maxWait.
func wait(after string, otherwise time.Duration) time.Duration {
	d := otherwise
	if s, err := strconv.Atoi(after); err == nil {
		d = time.Duration(min(max(s, 0), int(maxWait/time.Second))) * time.Second
	} else if at, err := http.ParseTime(after); err == nil {
		d = time.Until(at)
	}
	return min(max(d, 0), maxWait)
}
