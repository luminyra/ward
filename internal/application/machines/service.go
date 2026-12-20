// Package machines keeps an app's machines and signs them in: principals
// that are not people, such as AI agents, bots and executors. The app's
// backend makes and manages them, the user who owns one may stop it, and a
// machine trades an assertion signed with one of its keys for a short-lived
// access token of the app.
package machines

import (
	"context"
	"errors"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
	"github.com/luminyra/writ"
)

// Apps finds the app a call is for.
type Apps interface {
	// Get fails with app.ErrNotFound for an unknown app.
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
}

// Users finds the users who own machines.
type Users interface {
	// Get fails with user.ErrNotFound for an unknown user.
	Get(ctx context.Context, id uuid.UUID) (*user.User, error)
}

// Orgs finds the organizations machines act in.
type Orgs interface {
	// Get fails with org.ErrNotFound for an unknown organization.
	Get(ctx context.Context, id uuid.UUID) (*org.Organization, error)
}

// Transactor runs fn in a transaction that the repositories join.
type Transactor interface {
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Throttle counts the token requests of a machine, failing once it has made
// too many.
type Throttle interface {
	AllowMachine(ctx context.Context, machineID uuid.UUID) error
}

// Service makes, manages and signs in machines. Every method takes who asks:
// the app's backend, which reaches every machine of its app, or a user of
// it, who reaches only those they own. All fields but Layers are required.
//
// Each change is a writ command in a file of its own (create_machine.go,
// enroll_machine.go, ...), built once in usecase.Chain's layers, so that
// it runs in one transaction of Tx; the methods that change something run
// them. Reads call the repositories directly, and Token signs a machine in
// as tokens.go describes.
type Service struct {
	Apps     Apps
	Users    Users
	Orgs     Orgs
	Machines machine.Repository
	Tokens   TokenIssuer
	// Assertions verifies what machines sign to get tokens.
	Assertions AssertionVerifier
	Throttle   Throttle
	// EnrollmentTTL is how long an enrollment code works.
	EnrollmentTTL time.Duration
	Tx            Transactor
	Clock         clock.Clock
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and usecase.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

type commands struct {
	create               writ.Command[CreateMachine, *machine.Machine]
	update               writ.Command[UpdateMachine, *machine.Machine]
	setDisabled          writ.Command[SetMachineDisabled, *machine.Machine]
	delete               writ.Command[DeleteMachine, struct{}]
	addKey               writ.Command[AddMachineKey, *machine.Key]
	deleteKey            writ.Command[DeleteMachineKey, struct{}]
	createEnrollmentCode writ.Command[CreateEnrollmentCode, machine.EnrollmentCode]
	enroll               writ.Command[EnrollMachine, Enrolled]
}

// commands builds the commands on first use, once the fields are set.
func (s *Service) commands() *commands {
	s.once.Do(func() {
		layers := usecase.Chain(s.Layers, s.Tx)
		s.cmd = commands{
			create:               writ.NewCommand("machines.CreateMachine", createMachine{s}, layers...),
			update:               writ.NewCommand("machines.UpdateMachine", updateMachine{s}, layers...),
			setDisabled:          writ.NewCommand("machines.SetMachineDisabled", setMachineDisabled{s}, layers...),
			delete:               writ.NewCommand("machines.DeleteMachine", deleteMachine{s}, layers...),
			addKey:               writ.NewCommand("machines.AddMachineKey", addMachineKey{s}, layers...),
			deleteKey:            writ.NewCommand("machines.DeleteMachineKey", deleteMachineKey{s}, layers...),
			createEnrollmentCode: writ.NewCommand("machines.CreateEnrollmentCode", createEnrollmentCode{s}, layers...),
			enroll:               writ.NewCommand("machines.EnrollMachine", enrollMachine{s}, layers...),
		}
	})
	return &s.cmd
}

// Caller is who manages machines: an app's backend, with a zero UserID, or
// a signed-in user of the app, who reaches the machines they own alone.
type Caller struct {
	AppID  uuid.UUID
	UserID uuid.UUID
}

// NewMachine is a machine the app's backend makes. OwnerID and OrgID are
// zero for none.
type NewMachine struct {
	Kind    string
	Name    string
	OwnerID uuid.UUID
	OrgID   uuid.UUID
	Grants  machine.Grants
}

// Create makes a machine of the app, owned by a user of its pool or by the
// app, and acting in an organization of the pool or none.
func (s *Service) Create(ctx context.Context, appID uuid.UUID, n NewMachine) (*machine.Machine, error) {
	return s.commands().create.Handle(ctx, CreateMachine{AppID: appID, Machine: n})
}

// Get returns a machine the caller reaches, or machine.ErrNotFound.
func (s *Service) Get(ctx context.Context, who Caller, id uuid.UUID) (*machine.Machine, error) {
	m, err := s.Machines.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.AppID() != who.AppID || who.UserID != (uuid.UUID{}) && m.OwnerID() != who.UserID {
		return nil, machine.ErrNotFound
	}
	return m, nil
}

// List returns a page of the machines the caller reaches, of the owner
// unless it is zero, oldest first, and the ID to continue after.
func (s *Service) List(ctx context.Context, who Caller, ownerID, after uuid.UUID, size int) ([]*machine.Machine, uuid.UUID, error) {
	if who.UserID != (uuid.UUID{}) {
		ownerID = who.UserID
	}
	return page.Fetch(size, (*machine.Machine).ID, func(limit int) ([]*machine.Machine, error) {
		return s.Machines.List(ctx, who.AppID, ownerID, after, limit)
	})
}

// Update gives a machine of the app this name and these grants.
func (s *Service) Update(ctx context.Context, appID, id uuid.UUID, name string, g machine.Grants) (*machine.Machine, error) {
	return s.commands().update.Handle(ctx, UpdateMachine{AppID: appID, ID: id, Name: name, Grants: g})
}

// SetDisabled stops a machine getting tokens, or lets it again. A user may
// only stop one.
func (s *Service) SetDisabled(ctx context.Context, who Caller, id uuid.UUID, disabled bool) (*machine.Machine, error) {
	return s.commands().setDisabled.Handle(ctx, SetMachineDisabled{By: who, ID: id, Disabled: disabled})
}

// Delete removes a machine the caller reaches, with its keys, for good.
func (s *Service) Delete(ctx context.Context, who Caller, id uuid.UUID) error {
	_, err := s.commands().delete.Handle(ctx, DeleteMachine{By: who, ID: id})
	return err
}

// AddKey registers a public key of a machine of the app.
func (s *Service) AddKey(ctx context.Context, appID, id uuid.UUID, publicKey, name string, expiresAt *time.Time) (*machine.Key, error) {
	return s.commands().addKey.Handle(ctx, AddMachineKey{AppID: appID, ID: id, PublicKey: publicKey, Name: name, ExpiresAt: expiresAt})
}

// DeleteKey removes a key of a machine the caller reaches.
func (s *Service) DeleteKey(ctx context.Context, who Caller, id uuid.UUID, keyID string) error {
	_, err := s.commands().deleteKey.Handle(ctx, DeleteMachineKey{By: who, ID: id, KeyID: keyID})
	return err
}

// CreateEnrollmentCode returns a code with which a machine of the app
// registers a key of its own, voiding any earlier one.
func (s *Service) CreateEnrollmentCode(ctx context.Context, appID, id uuid.UUID) (machine.EnrollmentCode, error) {
	return s.commands().createEnrollmentCode.Handle(ctx, CreateEnrollmentCode{AppID: appID, ID: id})
}

// Enroll trades an enrollment code for the registration of the public key,
// and returns the machine and the key. An unknown, used or expired code, or
// one of a disabled machine, fails with machine.ErrInvalidEnrollment.
func (s *Service) Enroll(ctx context.Context, code, publicKey, name string) (*machine.Machine, *machine.Key, error) {
	enrolled, err := s.commands().enroll.Handle(ctx, EnrollMachine{Code: code, PublicKey: publicKey, Name: name})
	return enrolled.Machine, enrolled.Key, err
}

// change applies fn to a machine the caller reaches, and records kind.
func (s *Service) change(ctx context.Context, who Caller, id uuid.UUID, kind machine.EventKind, fn func(*machine.Machine) error) (*machine.Machine, error) {
	var changed *machine.Machine
	err := s.Machines.Update(ctx, id, func(m *machine.Machine) error {
		if m.AppID() != who.AppID || who.UserID != (uuid.UUID{}) && m.OwnerID() != who.UserID {
			return machine.ErrNotFound
		}
		changed = m
		return fn(m)
	})
	if err != nil {
		return nil, err
	}
	return changed, s.record(ctx, id, kind)
}

// addKey adds k to m, which the caller has locked or is about to.
func (s *Service) addKey(ctx context.Context, m *machine.Machine, k *machine.Key, kind machine.EventKind) error {
	// Lock the machine, so that two keys added at once count each other.
	return s.Machines.Update(ctx, m.ID(), func(locked *machine.Machine) error {
		if locked.Key(k.ID) != nil {
			return machine.ErrKeyExists
		}
		if len(locked.Keys()) >= machine.MaxKeys {
			return machine.ErrTooManyKeys
		}
		if err := s.Machines.AddKey(ctx, m.ID(), k); err != nil {
			return err
		}
		return s.record(ctx, m.ID(), kind)
	})
}

// Events returns a page of what happened to a machine of the app, newest
// first, and the event to continue before.
func (s *Service) Events(ctx context.Context, appID, id, before uuid.UUID, size int) ([]*machine.Event, uuid.UUID, error) {
	if _, err := s.Get(ctx, Caller{AppID: appID}, id); err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(size, func(e *machine.Event) uuid.UUID { return e.ID }, func(limit int) ([]*machine.Event, error) {
		return s.Machines.Events(ctx, id, before, limit)
	})
}

// record keeps that kind happened to the machine in the request of ctx.
func (s *Service) record(ctx context.Context, id uuid.UUID, kind machine.EventKind) error {
	return s.Machines.AddEvent(ctx, machine.NewEvent(ctx, id, kind, s.Clock.Now()))
}

// errOwner reports a machine whose owner may no longer sign in.
var errOwner = errors.New("machines: the owner may not sign in")
