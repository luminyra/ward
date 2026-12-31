// Package devicelogintest keeps sign-ins that wait for another device in
// memory, for tests.
package devicelogintest

import (
	"context"

	"github.com/luminyra/ward/internal/domain/devicelogin"
)

// Memory implements devicelogin.Repository for one goroutine, and allows every
// sign-in to begin until Refuse is set.
type Memory struct {
	Logins []*devicelogin.Login
	// Refuse is what AllowBegin fails with.
	Refuse error
	// Broken fails every use of the repository.
	Broken error
}

// NewMemory returns an empty repository.
func NewMemory() *Memory { return &Memory{} }

// AllowBegin fails with Refuse.
func (m *Memory) AllowBegin(context.Context) error { return m.Refuse }

func (m *Memory) Add(_ context.Context, l *devicelogin.Login) error {
	if m.Broken != nil {
		return m.Broken
	}
	kept := *l
	m.Logins = append(m.Logins, &kept)
	return nil
}

func (m *Memory) find(match func(*devicelogin.Login) bool) (*devicelogin.Login, error) {
	if m.Broken != nil {
		return nil, m.Broken
	}
	for _, l := range m.Logins {
		if match(l) {
			return l, nil
		}
	}
	return nil, devicelogin.ErrInvalid
}

func (m *Memory) BySecret(_ context.Context, secret devicelogin.Digest) (*devicelogin.Login, error) {
	l, err := m.find(func(l *devicelogin.Login) bool { return l.Secret == secret })
	if err != nil {
		return nil, err
	}
	found := *l
	return &found, nil
}

func (m *Memory) UpdateBySecret(_ context.Context, secret devicelogin.Digest, fn func(*devicelogin.Login) error) error {
	return m.update(func(l *devicelogin.Login) bool { return l.Secret == secret }, fn)
}

func (m *Memory) UpdateByCode(_ context.Context, code devicelogin.Digest, fn func(*devicelogin.Login) error) error {
	return m.update(func(l *devicelogin.Login) bool { return l.Code == code }, fn)
}

func (m *Memory) update(match func(*devicelogin.Login) bool, fn func(*devicelogin.Login) error) error {
	l, err := m.find(match)
	if err != nil {
		return err
	}
	changed := *l
	if err := fn(&changed); err != nil {
		return err
	}
	*l = changed
	return nil
}
