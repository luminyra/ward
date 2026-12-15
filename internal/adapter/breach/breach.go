// Package breach tells whether a password is known from a data breach, by
// asking a range API such as Have I Been Pwned's Pwned Passwords. Only the
// first five characters of the password's SHA-1 hash leave ward, which
// hundreds of other passwords share.
package breach

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // The API is keyed by SHA-1; nothing is protected with it.
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// timeout bounds how long a password waits for an answer.
	timeout = 2 * time.Second
	// maxAnswer bounds what is read of one; real ones are under 64 KiB.
	maxAnswer = 1 << 20
)

var rangeClient = &http.Client{
	Timeout:       timeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Off implements accounts.Breaches by knowing of none.
type Off struct{}

// Breached reports false.
func (Off) Breached(context.Context, string) bool { return false }

// RangeAPI implements accounts.Breaches with a range API.
type RangeAPI struct {
	base   string
	logger *slog.Logger
}

// NewRangeAPI asks the API at base, the URL that a hash prefix is appended
// to, such as https://api.pwnedpasswords.com/range.
func NewRangeAPI(base string, logger *slog.Logger) *RangeAPI {
	return &RangeAPI{base: strings.TrimSuffix(base, "/"), logger: logger}
}

// Breached reports whether password is known from a breach. When the API
// cannot say, it logs a warning and reports false, so that its outage does
// not stop users from setting passwords.
func (a *RangeAPI) Breached(ctx context.Context, password string) bool {
	found, err := a.lookup(ctx, password)
	if err != nil {
		a.logger.WarnContext(ctx, "password not checked against breaches", slog.Any("error", err))
	}
	return found
}

func (a *RangeAPI) lookup(ctx context.Context, password string) (bool, error) {
	sum := sha1.Sum([]byte(password)) //nolint:gosec // As above.
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/"+digest[:5], nil)
	if err != nil {
		return false, errors.New("breach: unusable API URL")
	}
	// Padding hides from an observer how many hashes share the prefix.
	req.Header.Set("Add-Padding", "true")
	req.Header.Set("User-Agent", "ward")
	resp, err := rangeClient.Do(req)
	if err != nil {
		// The URL in the error holds the prefix, which stays out of logs.
		if failed, ok := errors.AsType[*url.Error](err); ok {
			err = failed.Err
		}
		return false, fmt.Errorf("breach: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("breach: the API answered %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(io.LimitReader(resp.Body, maxAnswer))
	for lines.Scan() {
		// Each line is the rest of a hash and how often it was seen; padding
		// lines were seen 0 times.
		suffix, count, _ := strings.Cut(strings.TrimSpace(lines.Text()), ":")
		if strings.EqualFold(suffix, digest[5:]) {
			return count != "0", nil
		}
	}
	if err := lines.Err(); err != nil {
		return false, fmt.Errorf("breach: %w", err)
	}
	return false, nil
}
