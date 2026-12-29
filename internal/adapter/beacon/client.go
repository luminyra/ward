// Package beacon connects Ward to Beacon's private invitation API.
package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/ward/internal/application/admission"
)

type Client struct {
	base   string
	tokens map[string]string
	http   *http.Client
}

func New(base, tokens string) *Client {
	c := &Client{base: strings.TrimRight(base, "/"), http: &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if json.Unmarshal([]byte(tokens), &c.tokens) != nil {
		c.tokens = nil
	}
	return c
}

type result struct {
	ReservationID string `json:"reservationId"`
	OK            bool   `json:"ok"`
}

func (c *Client) call(ctx context.Context, id, action string, data map[string]string) (result, error) {
	for range 2 {
		out, err := c.request(ctx, id, action, data)
		if err == admission.ErrInvalid || err == nil && (action == "reserve" && out.ReservationID != "" || action != "reserve" && out.OK) {
			return out, err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return result{}, admission.ErrUnavailable
}

func (c *Client) request(ctx context.Context, id, action string, data map[string]string) (result, error) {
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
	resp, err := c.http.Do(req)
	if err != nil {
		return result{}, admission.ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var out result
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out) == nil {
			return out, nil
		}
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict:
		return result{}, admission.ErrInvalid
	}
	return result{}, admission.ErrUnavailable
}

func (c *Client) Reserve(ctx context.Context, id, code, requestID string) (string, error) {
	out, err := c.call(ctx, id, "reserve", map[string]string{"code": code, "requestId": requestID})
	return out.ReservationID, err
}

func (c *Client) Confirm(ctx context.Context, id, reservation, user string) error {
	_, err := c.call(ctx, id, "confirm", map[string]string{"reservationId": reservation, "userId": user})
	return err
}

func (c *Client) Release(ctx context.Context, id, reservation, user string) error {
	_, err := c.call(ctx, id, "release", map[string]string{"reservationId": reservation, "userId": user})
	return err
}
