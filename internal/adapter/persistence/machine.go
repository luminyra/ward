package persistence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/machine"
)

type machinePO struct {
	ID          uuid.UUID  `db:"id,pk"`
	AppID       uuid.UUID  `db:"app_id"`
	PoolID      uuid.UUID  `db:"pool_id"`
	Kind        string     `db:"kind"`
	DisplayName string     `db:"display_name"`
	OwnerID     *uuid.UUID `db:"owner_id"`
	OrgID       *uuid.UUID `db:"organization_id"`
	Roles       string     `db:"roles"`
	OrgRoles    string     `db:"organization_roles"`
	Scopes      string     `db:"scopes"`
	Disabled    bool       `db:"disabled"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

func machineOf(m *machine.Machine) *machinePO {
	return &machinePO{
		ID: m.ID(), AppID: m.AppID(), PoolID: m.PoolID(), Kind: m.Kind(), DisplayName: m.Name(),
		OwnerID: optionalID(m.OwnerID()), OrgID: optionalID(m.OrgID()),
		Roles: strings.Join(m.Roles, " "), OrgRoles: strings.Join(m.OrgRoles, " "), Scopes: strings.Join(m.Scopes, " "),
		Disabled: m.Disabled(), CreatedAt: m.CreatedAt(), UpdatedAt: m.UpdatedAt(),
	}
}

func (po machinePO) toDomain(keys []*machine.Key) *machine.Machine {
	var owner, organization uuid.UUID
	if po.OwnerID != nil {
		owner = *po.OwnerID
	}
	orgRoles := strings.Fields(po.OrgRoles)
	if po.OrgID != nil {
		organization = *po.OrgID
	} else {
		// The organization was deleted, and its roles with it.
		orgRoles = nil
	}
	return machine.Restore(machine.New{
		ID: po.ID, AppID: po.AppID, PoolID: po.PoolID, Kind: po.Kind, Name: po.DisplayName, OwnerID: owner, OrgID: organization,
		Grants: machine.Grants{Roles: strings.Fields(po.Roles), OrgRoles: orgRoles, Scopes: strings.Fields(po.Scopes)},
	}, po.Disabled, po.CreatedAt, po.UpdatedAt, keys)
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == (uuid.UUID{}) {
		return nil
	}
	return &id
}

type machineKeyPO struct {
	MachineID  uuid.UUID  `db:"machine_id"`
	ID         string     `db:"id"`
	PublicKey  []byte     `db:"public_key"`
	Name       string     `db:"name"`
	CreatedAt  time.Time  `db:"created_at"`
	ExpiresAt  *time.Time `db:"expires_at"`
	LastUsedAt *time.Time `db:"last_used_at"`
}

type machineEventPO struct {
	ID        uuid.UUID         `db:"id,pk"`
	MachineID uuid.UUID         `db:"machine_id"`
	Kind      machine.EventKind `db:"kind"`
	At        time.Time         `db:"at"`
	IP        string            `db:"ip"`
	UserAgent string            `db:"user_agent"`
}

type machineIDPO struct {
	ID uuid.UUID `db:"id"`
}

// MachineRepository implements machine.Repository.
type MachineRepository struct {
	db       *cask.DB
	machines *cask.Table[machinePO]
	events   *cask.Table[machineEventPO]
}

// NewMachineRepository keeps machines in db.
func NewMachineRepository(db *cask.DB) *MachineRepository {
	return &MachineRepository{db: db, machines: db.Table[machinePO]("machines"), events: db.Table[machineEventPO]("machine_events")}
}

func (r *MachineRepository) Add(ctx context.Context, m *machine.Machine) error {
	return r.machines.Insert(ctx, machineOf(m))
}

func (r *MachineRepository) Get(ctx context.Context, id uuid.UUID) (*machine.Machine, error) {
	return r.get(ctx, id)
}

func (r *MachineRepository) get(ctx context.Context, id uuid.UUID, opts ...cask.FindOption) (*machine.Machine, error) {
	po, err := r.machines.First(ctx, cask.Args{"id": id}, opts...)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, machine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	keys, err := r.keys(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	return po.toDomain(keys[id]), nil
}

// keys returns the keys of the machines, oldest first.
func (r *MachineRepository) keys(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]*machine.Key, error) {
	found := make(map[uuid.UUID][]*machine.Key, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	pos, err := r.db.List[machineKeyPO](ctx, `
		SELECT machine_id, id, public_key, name, created_at, expires_at, last_used_at FROM machine_keys
		WHERE machine_id IN (@ids) ORDER BY created_at, id`, cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	for _, po := range pos {
		k, err := machine.RestoreKey(po.ID, po.PublicKey, po.Name, po.CreatedAt, po.ExpiresAt, po.LastUsedAt)
		if err != nil {
			return nil, err
		}
		found[po.MachineID] = append(found[po.MachineID], k)
	}
	return found, nil
}

func (r *MachineRepository) Update(ctx context.Context, id uuid.UUID, fn func(*machine.Machine) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		m, err := r.get(ctx, id, cask.ForUpdate())
		if err != nil {
			return err
		}
		if err := fn(m); err != nil {
			return err
		}
		po := machineOf(m)
		return r.machines.Update(ctx, po, &po.DisplayName, &po.Roles, &po.OrgRoles, &po.Scopes, &po.Disabled, &po.UpdatedAt)
	})
}

func (r *MachineRepository) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := r.machines.DeleteWhere(ctx, cask.Args{"id": id})
	return err
}

// List orders by ID, which is made from the time of creation.
func (r *MachineRepository) List(ctx context.Context, appID, ownerID, after uuid.UUID, limit int) ([]*machine.Machine, error) {
	pos, err := r.db.List[machinePO](ctx, `
		SELECT * FROM machines
		WHERE app_id = @app AND (@any_owner OR owner_id = @owner) AND id > @after ORDER BY id LIMIT @limit`,
		cask.Args{"app": appID, "any_owner": ownerID == (uuid.UUID{}), "owner": ownerID, "after": after, "limit": limit})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	keys, err := r.keys(ctx, ids)
	if err != nil {
		return nil, err
	}
	found := make([]*machine.Machine, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain(keys[po.ID])
	}
	return found, nil
}

func (r *MachineRepository) OwnedBy(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	pos, err := r.db.List[machineIDPO](ctx, `SELECT id FROM machines WHERE owner_id = @owner ORDER BY id`, cask.Args{"owner": userID})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	return ids, nil
}

func (r *MachineRepository) AddKey(ctx context.Context, machineID uuid.UUID, k *machine.Key) error {
	der, err := k.DER()
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, `
		INSERT INTO machine_keys (machine_id, id, public_key, name, created_at, expires_at)
		VALUES (@machine, @id, @key, @name, @created, @expires)`,
		cask.Args{"machine": machineID, "id": k.ID, "key": der, "name": k.Name, "created": k.CreatedAt, "expires": k.ExpiresAt})
	if errors.Is(err, cask.ErrConflict) {
		return machine.ErrKeyExists
	}
	return err
}

func (r *MachineRepository) DeleteKey(ctx context.Context, machineID uuid.UUID, keyID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM machine_keys WHERE machine_id = @machine AND id = @id`,
		cask.Args{"machine": machineID, "id": keyID})
	return affected(res, err, machine.ErrKeyNotFound)
}

func (r *MachineRepository) KeyUsed(ctx context.Context, machineID uuid.UUID, keyID string, at time.Time) error {
	_, err := r.db.Exec(ctx, `UPDATE machine_keys SET last_used_at = @at WHERE machine_id = @machine AND id = @id`,
		cask.Args{"machine": machineID, "id": keyID, "at": at})
	return err
}

func (r *MachineRepository) SetEnrollment(ctx context.Context, machineID uuid.UUID, digest [sha256.Size]byte, expiresAt time.Time) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO machine_enrollments (machine_id, digest, expires_at) VALUES (@machine, @digest, @expires)
		ON CONFLICT (machine_id) DO UPDATE SET digest = excluded.digest, expires_at = excluded.expires_at`,
		cask.Args{"machine": machineID, "digest": digest[:], "expires": expiresAt})
	return err
}

func (r *MachineRepository) TakeEnrollment(ctx context.Context, digest [sha256.Size]byte, now time.Time) (uuid.UUID, error) {
	po, err := r.db.Get[machineIDPO](ctx, `
		DELETE FROM machine_enrollments WHERE digest = @digest AND expires_at > @now RETURNING machine_id AS id`,
		cask.Args{"digest": digest[:], "now": now})
	if errors.Is(err, cask.ErrNotFound) {
		return uuid.UUID{}, machine.ErrInvalidEnrollment
	}
	return po.ID, err
}

func (r *MachineRepository) UseAssertion(ctx context.Context, machineID uuid.UUID, id string, expiresAt time.Time) error {
	res, err := r.db.Exec(ctx, `
		INSERT INTO machine_assertions (machine_id, jti, expires_at) VALUES (@machine, @jti, @expires)
		ON CONFLICT (machine_id, jti) DO NOTHING`,
		cask.Args{"machine": machineID, "jti": id, "expires": expiresAt})
	return affected(res, err, machine.ErrReplayed)
}

func (r *MachineRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	var total int64
	for _, statement := range []string{
		`DELETE FROM machine_enrollments WHERE expires_at <= @now`,
		`DELETE FROM machine_assertions WHERE expires_at <= @now`,
	} {
		res, err := r.db.Exec(ctx, statement, cask.Args{"now": now})
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (r *MachineRepository) AddEvent(ctx context.Context, e *machine.Event) error {
	return r.events.Insert(ctx, &machineEventPO{
		ID: e.ID, MachineID: e.MachineID, Kind: e.Kind, At: e.At, IP: e.Client.IP, UserAgent: e.Client.UserAgent,
	})
}

func (r *MachineRepository) Events(ctx context.Context, machineID, before uuid.UUID, limit int) ([]*machine.Event, error) {
	pos, err := r.db.List[machineEventPO](ctx, `
		SELECT * FROM machine_events
		WHERE machine_id = @machine AND (@all OR id < @before)
		ORDER BY id DESC LIMIT @limit`,
		cask.Args{"machine": machineID, "all": before == uuid.UUID{}, "before": before, "limit": limit})
	if err != nil {
		return nil, err
	}
	events := make([]*machine.Event, len(pos))
	for i, po := range pos {
		events[i] = &machine.Event{
			ID: po.ID, MachineID: po.MachineID, Kind: po.Kind, At: po.At,
			Client: activity.Client{IP: po.IP, UserAgent: po.UserAgent},
		}
	}
	return events, nil
}

func (r *MachineRepository) DeleteEventsBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM machine_events WHERE at < @t`, cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// affected returns none when a statement that ran changed no row, or the
// statement's error.
func affected(res sql.Result, err, none error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return none
	}
	return err
}
