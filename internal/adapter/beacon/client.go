// Package beacon connects Ward to Beacon's private invitation API.
package beacon

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/admission"
)

// ErrRefused reports a confirmation that Beacon will never accept.
var ErrRefused = errors.New("beacon refused the confirmation")

// Client calls Beacon with the invitation key of each app.
type Client struct {
	base   string
	tokens map[string]string
	http   *http.Client
}

// New returns a client of the Beacon at base. tokens is a JSON object of the
// invitation key of each app ID, or empty.
func New(base, tokens string) (*Client, error) {
	keys, err := ParseTokens(tokens)
	if err != nil {
		return nil, err
	}
	return &Client{base: strings.TrimRight(base, "/"), tokens: keys, http: &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// ParseTokens reads the invitation keys by app ID. Its error quotes none.
func ParseTokens(tokens string) (map[string]string, error) {
	if strings.TrimSpace(tokens) == "" {
		return nil, nil
	}
	var keys map[string]string
	if json.Unmarshal([]byte(tokens), &keys) != nil {
		return nil, errors.New("beacon tokens: not a JSON object of strings")
	}
	return keys, nil
}

// Configured reports whether Beacon can be asked about the app's invitations.
func (c *Client) Configured(appID uuid.UUID) bool {
	return c.base != "" && c.tokens[appID.String()] != ""
}

type result struct {
	ReservationID string `json:"reservationId"`
	OK            bool   `json:"ok"`
	Error         string `json:"error"`
}

func (c *Client) call(ctx context.Context, id, action, key string, data map[string]string) (result, error) {
	for range 2 {
		out, err := c.request(ctx, id, action, key, data)
		if errors.Is(err, admission.ErrInvalid) || errors.Is(err, ErrRefused) || err == nil && (action == "reserve" && out.ReservationID != "" || action != "reserve" && out.OK) {
			return out, err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return result{}, admission.ErrUnavailable
}

func (c *Client) request(ctx context.Context, id, action, key string, data map[string]string) (result, error) {
	if c.base == "" || c.tokens[id] == "" {
		return result{}, admission.ErrUnavailable
	}
	body, err := json.Marshal(data)
	if err != nil {
		return result{}, admission.ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/internal/v1/apps/"+id+"/invitations/"+action, bytes.NewReader(body))
	if err != nil {
		return result{}, admission.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.tokens[id])
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		// In a header, as a Beacon that does not know the key ignores it there.
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return result{}, admission.ErrUnavailable
	}
	defer resp.Body.Close()
	var out result
	read := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out)
	switch resp.StatusCode {
	case http.StatusOK:
		if read == nil {
			return out, nil
		}
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict:
		if action != "confirm" {
			return result{}, admission.ErrInvalid
		}
		// An account waits for this answer, so take it from Beacon alone: a
		// proxy without a route answers 404 too, and Beacon itself 409 for an
		// app whose enrollment does not match its configuration.
		switch out.Error {
		case "invalid request", "unavailable", "invitation conflict":
			return result{}, fmt.Errorf("%w: %d %s", ErrRefused, resp.StatusCode, out.Error)
		}
	}
	return result{}, admission.ErrUnavailable
}

// Reserve holds a use of the code for the user, under a key made of the holder
// that tells Beacon nothing about them.
func (c *Client) Reserve(ctx context.Context, id, code, holder, user string) (string, error) {
	mac := hmac.New(sha256.New, []byte(c.tokens[id]))
	mac.Write([]byte(holder))
	out, err := c.call(ctx, id, "reserve", hex.EncodeToString(mac.Sum(nil)), map[string]string{"code": code, "requestId": user})
	return out.ReservationID, err
}

// Confirm spends the reservation on the user. It fails with ErrRefused when
// Beacon's answer is final, and with admission.ErrUnavailable when a later try
// may succeed.
func (c *Client) Confirm(ctx context.Context, id, reservation, user string) error {
	_, err := c.call(ctx, id, "confirm", "", map[string]string{"reservationId": reservation, "userId": user})
	return err
}

// Release gives up the user's reservation, whose ID is empty if it was lost.
func (c *Client) Release(ctx context.Context, id, reservation, user string) error {
	_, err := c.call(ctx, id, "release", "", map[string]string{"reservationId": reservation, "userId": user})
	return err
}
