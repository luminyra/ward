package sms

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/hail"
)

func TestUnexpired(t *testing.T) {
	sent := 0
	send := unexpired(func(context.Context, hail.Delivery) error { sent++; return nil })
	at := func(at time.Time) hail.Delivery {
		return hail.Delivery{Event: hail.Event{Headers: map[string]string{headerExpire: at.Format(time.RFC3339Nano)}}}
	}
	if err := send(t.Context(), at(time.Now().Add(time.Minute))); err != nil || sent != 1 {
		t.Fatalf("in time: %v, %d sent", err, sent)
	}
	if err := send(t.Context(), hail.Delivery{}); err != nil || sent != 2 {
		t.Fatalf("staged by an earlier ward: %v, %d sent", err, sent)
	}
	if err := send(t.Context(), at(time.Now().Add(-time.Second))); !errors.Is(err, errExpired) || sent != 2 {
		t.Fatalf("too late: %v, %d sent", err, sent)
	}
}
