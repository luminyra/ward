// Package keys derives Ward's published and signing keys from PostgreSQL.
package keys

import (
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/tick"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

const (
	rotationAge = 30 * 24 * time.Hour
	publishLead = 2 * time.Hour
	publishTail = 3 * time.Hour
)

var (
	errNoSigningKey = errors.New("ward: no current signing key")
	errKeyMaterial  = errors.New("ward: invalid signing key material")
)

type Manager struct {
	store     *store.Store
	cipher    *secret.KeyCipher
	algorithm string
	now       func() time.Time

	mu        sync.Mutex
	published map[string]bool
	ring      atomic.Pointer[seal.KeyRing]
}

// New prepares a key manager. Bootstrap must run before the services start.
func New(s *store.Store, cipher *secret.KeyCipher, algorithm string, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{store: s, cipher: cipher, algorithm: algorithm, now: now}
}

// Ring returns the process's key ring once its first snapshot is ready.
func (m *Manager) Ring() *seal.KeyRing { return m.ring.Load() }

// Bootstrap initializes an empty installation without generating a second key
// if another replica has already initialized it.
func (m *Manager) Bootstrap(ctx context.Context) error {
	_, err := m.store.LockOpenKey(ctx)
	if errors.Is(err, cask.ErrNotFound) {
		row, err := m.generate(m.now())
		if err != nil {
			return err
		}
		if err := m.store.SigningKeys.Insert(ctx, &row); err != nil && !errors.Is(err, cask.ErrConflict) {
			return errors.New("ward: could not create the initial signing key")
		}
	} else if err != nil {
		return errors.New("ward: could not read the initial signing key")
	}
	return m.Reload(ctx)
}

// Rotate publishes a successor and schedules the current key's retirement.
// record writes the key.rotated event in the same transaction.
func (m *Manager) Rotate(ctx context.Context, record func(context.Context, string) error) error {
	now := m.now()
	if err := m.store.DB.Tx(ctx, func(ctx context.Context) error {
		current, err := m.store.LockOpenKey(ctx)
		if err != nil || !current.NotBefore.Before(now.Add(-rotationAge)) {
			return err
		}
		next, err := m.generate(now.Add(publishLead))
		if err != nil {
			return err
		}
		end := now.Add(publishTail)
		current.NotAfter = &end
		if err := m.store.SigningKeys.Update(ctx, &current, &current.NotAfter); err != nil {
			return err
		}
		if err := m.store.SigningKeys.Insert(ctx, &next); err != nil {
			return err
		}
		return record(ctx, next.KID)
	}); err != nil {
		return errors.New("ward: signing key rotation failed")
	}
	return nil
}

// Reload updates the ring in publication, activation, and removal order.
func (m *Manager) Reload(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	rows, err := m.store.ListPublishedKeys(ctx, now)
	if err != nil {
		return errors.New("ward: could not read published signing keys")
	}
	return m.syncRing(rows, now)
}

func (m *Manager) syncRing(rows []store.SigningKey, now time.Time) error {
	published, active := selectKeys(rows, now)
	if active == "" {
		return errNoSigningKey
	}
	keys := make(map[string]seal.SigningKey, len(published))
	for _, row := range published {
		if m.published[row.KID] {
			continue
		}
		key, err := m.decode(row)
		if err != nil {
			return err
		}
		keys[row.KID] = key
	}
	ring := m.Ring()
	if ring == nil {
		initial, err := seal.NewKeyRing(keys[active])
		if err != nil {
			return errKeyMaterial
		}
		delete(keys, active)
		for _, key := range keys {
			if err := initial.Add(key); err != nil {
				return errKeyMaterial
			}
		}
		m.published = make(map[string]bool, len(published))
		for _, row := range published {
			m.published[row.KID] = true
		}
		m.ring.Store(initial)
		return nil
	}
	for _, key := range keys {
		if err := ring.Add(key); err != nil {
			return errKeyMaterial
		}
		m.published[key.ID] = true
	}
	if ring.Active() != active {
		if err := ring.Activate(active); err != nil {
			return errKeyMaterial
		}
	}
	for kid := range m.published {
		if slices.ContainsFunc(published, func(row store.SigningKey) bool { return row.KID == kid }) {
			continue
		}
		if err := ring.Remove(kid); err != nil {
			return errKeyMaterial
		}
		delete(m.published, kid)
	}
	return nil
}

func selectKeys(rows []store.SigningKey, now time.Time) (published []store.SigningKey, active string) {
	var latest time.Time
	for _, row := range rows {
		if row.NotAfter != nil && !now.Before(*row.NotAfter) {
			continue
		}
		published = append(published, row)
		if !row.NotBefore.After(now) && (active == "" || latest.Before(row.NotBefore)) {
			latest = row.NotBefore
			active = row.KID
		}
	}
	return published, active
}

func (m *Manager) generate(notBefore time.Time) (store.SigningKey, error) {
	key, err := seal.GenerateKey(m.algorithm)
	if err != nil {
		return store.SigningKey{}, errKeyMaterial
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(key.Signer)
	if err != nil {
		return store.SigningKey{}, errKeyMaterial
	}
	defer clear(encoded)
	return store.SigningKey{
		KID: key.ID, Algorithm: key.Algorithm, PrivateEnc: m.cipher.Seal(key.ID, encoded), NotBefore: notBefore,
	}, nil
}

func (m *Manager) decode(row store.SigningKey) (seal.SigningKey, error) {
	encoded, _, err := m.cipher.Open(row.KID, row.PrivateEnc)
	if err != nil {
		return seal.SigningKey{}, errKeyMaterial
	}
	defer clear(encoded)
	key, err := x509.ParsePKCS8PrivateKey(encoded)
	if err != nil {
		return seal.SigningKey{}, errKeyMaterial
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return seal.SigningKey{}, errKeyMaterial
	}
	return seal.SigningKey{ID: row.KID, Algorithm: row.Algorithm, Signer: signer}, nil
}

// Schedulers creates the cluster-wide rotation and cleanup scheduler and
// the process-local key reload scheduler.
func (m *Manager) Schedulers(logger *slog.Logger, lockoutWindow, auditRetention time.Duration, record func(context.Context, string) error) (cluster, local *tick.Scheduler) {
	cluster = &tick.Scheduler{Location: time.UTC, Claimer: m.store, Logger: logger}
	cluster.Add(
		tick.Job{Name: "keys.rotate", Schedule: tick.Every(time.Hour), Run: func(ctx context.Context) error {
			return m.Rotate(ctx, record)
		}},
		tick.Job{Name: "cleanup", Schedule: tick.Daily(3, 0), Run: func(ctx context.Context) error {
			return m.cleanup(ctx, lockoutWindow, auditRetention)
		}},
	)
	local = &tick.Scheduler{Location: time.UTC, Logger: logger}
	local.Add(tick.Job{Name: "keys.reload", Schedule: tick.Every(30 * time.Second), Run: m.Reload})
	return cluster, local
}
