package rpc

import (
	"context"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
)

// MachineUseCases are the use cases of MachineService; see machines.Service.
type MachineUseCases interface {
	Create(ctx context.Context, appID uuid.UUID, n machines.NewMachine) (*machine.Machine, error)
	Get(ctx context.Context, who machines.Caller, id uuid.UUID) (*machine.Machine, error)
	List(ctx context.Context, who machines.Caller, ownerID, after uuid.UUID, size int) ([]*machine.Machine, uuid.UUID, error)
	Update(ctx context.Context, appID, id uuid.UUID, name string, g machine.Grants) (*machine.Machine, error)
	SetDisabled(ctx context.Context, who machines.Caller, id uuid.UUID, disabled bool) (*machine.Machine, error)
	Delete(ctx context.Context, who machines.Caller, id uuid.UUID) error
	AddKey(ctx context.Context, appID, id uuid.UUID, publicKey, name string, expiresAt *time.Time) (*machine.Key, error)
	DeleteKey(ctx context.Context, who machines.Caller, id uuid.UUID, keyID string) error
	CreateEnrollmentCode(ctx context.Context, appID, id uuid.UUID) (machine.EnrollmentCode, error)
	Enroll(ctx context.Context, code, publicKey, name string) (*machine.Machine, *machine.Key, error)
	Events(ctx context.Context, appID, id, before uuid.UUID, size int) ([]*machine.Event, uuid.UUID, error)
}

// MachineServer implements MachineService. A malformed machine ID names no
// machine.
type MachineServer struct {
	machinev1.UnimplementedMachineServiceServer
	machines MachineUseCases
}

// NewMachineServer serves MachineService with the machine use cases.
func NewMachineServer(m MachineUseCases) *MachineServer {
	return &MachineServer{machines: m}
}

func (s *MachineServer) CreateMachine(ctx context.Context, req *machinev1.CreateMachineRequest) (*machinev1.Machine, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	n := machines.NewMachine{
		Kind: req.GetKind(), Name: req.GetDisplayName(),
		Grants: machine.Grants{Roles: req.GetRoles(), OrgRoles: req.GetOrganizationRoles(), Scopes: req.GetScopes()},
	}
	if raw := req.GetOwnerUserId(); raw != "" {
		if n.OwnerID, err = user.ParseID(raw); err != nil {
			return nil, err
		}
	}
	if raw := req.GetOrganizationId(); raw != "" {
		if n.OrgID, err = uuid.Parse(raw); err != nil {
			return nil, org.ErrNotFound
		}
	}
	m, err := s.machines.Create(ctx, appID, n)
	if err != nil {
		return nil, err
	}
	return machineToProto(m), nil
}

func (s *MachineServer) ListMachines(ctx context.Context, req *machinev1.ListMachinesRequest) (*machinev1.ListMachinesResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	var owner uuid.UUID
	if raw := req.GetOwnerUserId(); raw != "" {
		if owner, err = user.ParseID(raw); err != nil {
			// A filter by a user that cannot exist matches nothing, as one
			// by an unknown user does.
			return &machinev1.ListMachinesResponse{}, nil //nolint:nilerr // see above
		}
	}
	return s.list(ctx, machines.Caller{AppID: appID}, owner, req.GetPageToken(), req.GetPageSize())
}

func (s *MachineServer) ListMyMachines(ctx context.Context, req *machinev1.ListMyMachinesRequest) (*machinev1.ListMachinesResponse, error) {
	who, err := machineCaller(ctx)
	if err != nil {
		return nil, err
	}
	return s.list(ctx, who, who.UserID, req.GetPageToken(), req.GetPageSize())
}

func (s *MachineServer) list(ctx context.Context, who machines.Caller, owner uuid.UUID, token string, size int32) (*machinev1.ListMachinesResponse, error) {
	after, err := pageToken(token)
	if err != nil {
		return nil, err
	}
	found, next, err := s.machines.List(ctx, who, owner, after, int(size))
	if err != nil {
		return nil, err
	}
	resp := &machinev1.ListMachinesResponse{Machines: make([]*machinev1.Machine, len(found)), NextPageToken: nextToken(next)}
	for i, m := range found {
		resp.Machines[i] = machineToProto(m)
	}
	return resp, nil
}

func (s *MachineServer) GetMachine(ctx context.Context, req *machinev1.GetMachineRequest) (*machinev1.Machine, error) {
	who, id, err := backendAndMachine(ctx, req.GetMachineId())
	if err != nil {
		return nil, err
	}
	m, err := s.machines.Get(ctx, who, id)
	if err != nil {
		return nil, err
	}
	out := machineToProto(m)
	if onlyReads(ctx) {
		out.Keys = nil
	}
	return out, nil
}

func (s *MachineServer) UpdateMachine(ctx context.Context, req *machinev1.UpdateMachineRequest) (*machinev1.Machine, error) {
	who, id, err := backendAndMachine(ctx, req.GetMachineId())
	if err != nil {
		return nil, err
	}
	m, err := s.machines.Update(ctx, who.AppID, id, req.GetDisplayName(),
		machine.Grants{Roles: req.GetRoles(), OrgRoles: req.GetOrganizationRoles(), Scopes: req.GetScopes()})
	if err != nil {
		return nil, err
	}
	return machineToProto(m), nil
}

func (s *MachineServer) DisableMachine(ctx context.Context, req *machinev1.DisableMachineRequest) (*machinev1.Machine, error) {
	return s.setDisabled(ctx, backendAndMachine, req.GetMachineId(), true)
}

func (s *MachineServer) EnableMachine(ctx context.Context, req *machinev1.EnableMachineRequest) (*machinev1.Machine, error) {
	return s.setDisabled(ctx, backendAndMachine, req.GetMachineId(), false)
}

func (s *MachineServer) DisableMyMachine(ctx context.Context, req *machinev1.DisableMyMachineRequest) (*machinev1.Machine, error) {
	return s.setDisabled(ctx, ownerAndMachine, req.GetMachineId(), true)
}

func (s *MachineServer) setDisabled(ctx context.Context, caller callerOfMachine, raw string, disabled bool) (*machinev1.Machine, error) {
	who, id, err := caller(ctx, raw)
	if err != nil {
		return nil, err
	}
	m, err := s.machines.SetDisabled(ctx, who, id, disabled)
	if err != nil {
		return nil, err
	}
	return machineToProto(m), nil
}

func (s *MachineServer) DeleteMachine(ctx context.Context, req *machinev1.DeleteMachineRequest) (*machinev1.DeleteMachineResponse, error) {
	return s.delete(ctx, backendAndMachine, req.GetMachineId())
}

func (s *MachineServer) DeleteMyMachine(ctx context.Context, req *machinev1.DeleteMyMachineRequest) (*machinev1.DeleteMachineResponse, error) {
	return s.delete(ctx, ownerAndMachine, req.GetMachineId())
}

func (s *MachineServer) delete(ctx context.Context, caller callerOfMachine, raw string) (*machinev1.DeleteMachineResponse, error) {
	who, id, err := caller(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := s.machines.Delete(ctx, who, id); err != nil {
		return nil, err
	}
	return &machinev1.DeleteMachineResponse{}, nil
}

func (s *MachineServer) AddMachineKey(ctx context.Context, req *machinev1.AddMachineKeyRequest) (*machinev1.MachineKey, error) {
	who, id, err := backendAndMachine(ctx, req.GetMachineId())
	if err != nil {
		return nil, err
	}
	var expires *time.Time
	if req.GetExpireTime() != nil {
		t := req.GetExpireTime().AsTime()
		expires = &t
	}
	k, err := s.machines.AddKey(ctx, who.AppID, id, req.GetPublicKey(), req.GetName(), expires)
	if err != nil {
		return nil, err
	}
	return keyToProto(k), nil
}

func (s *MachineServer) DeleteMachineKey(ctx context.Context, req *machinev1.DeleteMachineKeyRequest) (*machinev1.DeleteMachineKeyResponse, error) {
	return s.deleteKey(ctx, backendAndMachine, req.GetMachineId(), req.GetKeyId())
}

func (s *MachineServer) DeleteMyMachineKey(ctx context.Context, req *machinev1.DeleteMyMachineKeyRequest) (*machinev1.DeleteMachineKeyResponse, error) {
	return s.deleteKey(ctx, ownerAndMachine, req.GetMachineId(), req.GetKeyId())
}

func (s *MachineServer) deleteKey(ctx context.Context, caller callerOfMachine, raw, keyID string) (*machinev1.DeleteMachineKeyResponse, error) {
	who, id, err := caller(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := s.machines.DeleteKey(ctx, who, id, keyID); err != nil {
		return nil, err
	}
	return &machinev1.DeleteMachineKeyResponse{}, nil
}

func (s *MachineServer) CreateEnrollmentCode(ctx context.Context, req *machinev1.CreateEnrollmentCodeRequest) (*machinev1.EnrollmentCode, error) {
	who, id, err := backendAndMachine(ctx, req.GetMachineId())
	if err != nil {
		return nil, err
	}
	code, err := s.machines.CreateEnrollmentCode(ctx, who.AppID, id)
	if err != nil {
		return nil, err
	}
	return &machinev1.EnrollmentCode{Code: code.Code, ExpireTime: timestamppb.New(code.ExpiresAt)}, nil
}

func (s *MachineServer) EnrollMachine(ctx context.Context, req *machinev1.EnrollMachineRequest) (*machinev1.EnrollMachineResponse, error) {
	m, k, err := s.machines.Enroll(ctx, req.GetCode(), req.GetPublicKey(), req.GetName())
	if err != nil {
		return nil, err
	}
	return &machinev1.EnrollMachineResponse{Machine: machineToProto(m), KeyId: k.ID}, nil
}

func (s *MachineServer) ListMachineEvents(ctx context.Context, req *machinev1.ListMachineEventsRequest) (*machinev1.ListMachineEventsResponse, error) {
	who, id, err := backendAndMachine(ctx, req.GetMachineId())
	if err != nil {
		return nil, err
	}
	before, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	events, next, err := s.machines.Events(ctx, who.AppID, id, before, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &machinev1.ListMachineEventsResponse{Events: make([]*machinev1.MachineEvent, len(events)), NextPageToken: nextToken(next)}
	for i, e := range events {
		resp.Events[i] = &machinev1.MachineEvent{
			Type: string(e.Kind), Time: timestamppb.New(e.At), IpAddress: e.Client.IP, UserAgent: e.Client.UserAgent,
		}
	}
	return resp, nil
}

// callerOfMachine reads who asks about a machine, and its ID.
type callerOfMachine func(ctx context.Context, raw string) (machines.Caller, uuid.UUID, error)

// backendAndMachine reads the app's backend and a machine ID.
func backendAndMachine(ctx context.Context, raw string) (machines.Caller, uuid.UUID, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return machines.Caller{}, uuid.UUID{}, err
	}
	id, err := machine.ParseID(raw)
	return machines.Caller{AppID: appID}, id, err
}

// ownerAndMachine reads the signed-in user and a machine ID.
func ownerAndMachine(ctx context.Context, raw string) (machines.Caller, uuid.UUID, error) {
	who, err := machineCaller(ctx)
	if err != nil {
		return machines.Caller{}, uuid.UUID{}, err
	}
	id, err := machine.ParseID(raw)
	return who, id, err
}

// machineCaller returns the signed-in user, as one who owns machines.
func machineCaller(ctx context.Context) (machines.Caller, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return machines.Caller{}, err
	}
	return machines.Caller{AppID: who.AppID, UserID: who.UserID}, nil
}

func machineToProto(m *machine.Machine) *machinev1.Machine {
	out := &machinev1.Machine{
		MachineId: m.PublicID(), Kind: m.Kind(), DisplayName: m.Name(),
		Roles: m.Roles, OrganizationRoles: m.OrgRoles, Scopes: m.Scopes, Disabled: m.Disabled(),
		CreateTime: timestamppb.New(m.CreatedAt()), UpdateTime: timestamppb.New(m.UpdatedAt()),
	}
	if id := m.OwnerID(); id != (uuid.UUID{}) {
		out.OwnerUserId = id.String()
	}
	if id := m.OrgID(); id != (uuid.UUID{}) {
		out.OrganizationId = id.String()
	}
	for _, k := range m.Keys() {
		out.Keys = append(out.Keys, keyToProto(k))
	}
	return out
}

func keyToProto(k *machine.Key) *machinev1.MachineKey {
	out := &machinev1.MachineKey{KeyId: k.ID, Algorithm: k.Algorithm, Name: k.Name, CreateTime: timestamppb.New(k.CreatedAt)}
	if k.ExpiresAt != nil {
		out.ExpireTime = timestamppb.New(*k.ExpiresAt)
	}
	if k.LastUsedAt != nil {
		out.LastUseTime = timestamppb.New(*k.LastUsedAt)
	}
	return out
}
