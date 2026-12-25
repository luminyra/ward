package rpc

import (
	"context"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
)

// AccessUseCases are the use cases of AccessService; see access.Service.
type AccessUseCases interface {
	Create(ctx context.Context, appID uuid.UUID, name string) (*org.Organization, error)
	Get(ctx context.Context, appID, orgID uuid.UUID) (*org.Organization, error)
	List(ctx context.Context, appID, after uuid.UUID, size int) ([]*org.Organization, uuid.UUID, error)
	Rename(ctx context.Context, appID, orgID uuid.UUID, name string) (*org.Organization, error)
	Delete(ctx context.Context, appID, orgID uuid.UUID) error
	Members(ctx context.Context, appID, orgID, after uuid.UUID, size int) ([]org.Member, uuid.UUID, error)
	SetMember(ctx context.Context, appID, orgID, userID uuid.UUID, roles []string) (org.Member, error)
	RemoveMember(ctx context.Context, appID, orgID, userID uuid.UUID) error
	SetRoles(ctx context.Context, appID, userID uuid.UUID, roles []string) ([]string, error)
	WithRoles(ctx context.Context, appID uuid.UUID, roles []string, after uuid.UUID, size int) ([]org.UserRoles, uuid.UUID, error)
	Of(ctx context.Context, appID, userID uuid.UUID) (access.Access, error)
}

// AccessServer implements AccessService.
type AccessServer struct {
	accessv1.UnimplementedAccessServiceServer
	access AccessUseCases
}

// NewAccessServer serves AccessService with the access use cases.
func NewAccessServer(access AccessUseCases) *AccessServer {
	return &AccessServer{access: access}
}

func (s *AccessServer) CreateOrganization(ctx context.Context, req *accessv1.CreateOrganizationRequest) (*accessv1.Organization, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.access.Create(ctx, appID, req.GetName())
	if err != nil {
		return nil, err
	}
	return organizationToProto(o), nil
}

func (s *AccessServer) ListOrganizations(ctx context.Context, req *accessv1.ListOrganizationsRequest) (*accessv1.ListOrganizationsResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	after, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, next, err := s.access.List(ctx, appID, after, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &accessv1.ListOrganizationsResponse{Organizations: make([]*accessv1.Organization, len(found)), NextPageToken: nextToken(next)}
	for i, o := range found {
		resp.Organizations[i] = organizationToProto(o)
	}
	return resp, nil
}

func (s *AccessServer) GetOrganization(ctx context.Context, req *accessv1.GetOrganizationRequest) (*accessv1.Organization, error) {
	appID, orgID, err := callerAndOrg(ctx, req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	o, err := s.access.Get(ctx, appID, orgID)
	if err != nil {
		return nil, err
	}
	return organizationToProto(o), nil
}

func (s *AccessServer) RenameOrganization(ctx context.Context, req *accessv1.RenameOrganizationRequest) (*accessv1.Organization, error) {
	appID, orgID, err := callerAndOrg(ctx, req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	o, err := s.access.Rename(ctx, appID, orgID, req.GetName())
	if err != nil {
		return nil, err
	}
	return organizationToProto(o), nil
}

func (s *AccessServer) DeleteOrganization(ctx context.Context, req *accessv1.DeleteOrganizationRequest) (*accessv1.DeleteOrganizationResponse, error) {
	appID, orgID, err := callerAndOrg(ctx, req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	if err := s.access.Delete(ctx, appID, orgID); err != nil {
		return nil, err
	}
	return &accessv1.DeleteOrganizationResponse{}, nil
}

func (s *AccessServer) ListMembers(ctx context.Context, req *accessv1.ListMembersRequest) (*accessv1.ListMembersResponse, error) {
	appID, orgID, err := callerAndOrg(ctx, req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	after, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	members, next, err := s.access.Members(ctx, appID, orgID, after, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &accessv1.ListMembersResponse{Members: make([]*accessv1.Member, len(members)), NextPageToken: nextToken(next)}
	for i, m := range members {
		resp.Members[i] = memberToProto(m)
	}
	return resp, nil
}

func (s *AccessServer) SetMember(ctx context.Context, req *accessv1.SetMemberRequest) (*accessv1.Member, error) {
	appID, orgID, userID, err := callerOrgAndUser(ctx, req.GetOrganizationId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	m, err := s.access.SetMember(ctx, appID, orgID, userID, req.GetRoles())
	if err != nil {
		return nil, err
	}
	return memberToProto(m), nil
}

func (s *AccessServer) RemoveMember(ctx context.Context, req *accessv1.RemoveMemberRequest) (*accessv1.RemoveMemberResponse, error) {
	appID, orgID, userID, err := callerOrgAndUser(ctx, req.GetOrganizationId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err := s.access.RemoveMember(ctx, appID, orgID, userID); err != nil {
		return nil, err
	}
	return &accessv1.RemoveMemberResponse{}, nil
}

func (s *AccessServer) SetRoles(ctx context.Context, req *accessv1.SetRolesRequest) (*accessv1.Roles, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	userID, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	roles, err := s.access.SetRoles(ctx, appID, userID, req.GetRoles())
	if err != nil {
		return nil, err
	}
	return &accessv1.Roles{Roles: roles}, nil
}

func (s *AccessServer) GetAccess(ctx context.Context, req *accessv1.GetAccessRequest) (*accessv1.Access, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	userID, err := user.ParseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	found, err := s.access.Of(ctx, appID, userID)
	if err != nil {
		return nil, err
	}
	return &accessv1.Access{Roles: found.Roles, Organizations: membershipsToProto(found.Organizations)}, nil
}

func (s *AccessServer) ListUsersWithRoles(ctx context.Context, req *accessv1.ListUsersWithRolesRequest) (*accessv1.ListUsersWithRolesResponse, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	after, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, next, err := s.access.WithRoles(ctx, appID, req.GetRoles(), after, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	resp := &accessv1.ListUsersWithRolesResponse{Users: make([]*accessv1.UserRoles, len(found)), NextPageToken: nextToken(next)}
	for i, u := range found {
		resp.Users[i] = &accessv1.UserRoles{UserId: u.UserID.String(), Roles: u.Roles}
	}
	return resp, nil
}

func (s *AccessServer) GetCallingKey(ctx context.Context, _ *accessv1.GetCallingKeyRequest) (*accessv1.CallingKey, error) {
	appID, err := CallerApp(ctx)
	if err != nil {
		return nil, err
	}
	return &accessv1.CallingKey{AppId: appID.String(), ReadOnly: onlyReads(ctx)}, nil
}

func (s *AccessServer) ListMyOrganizations(ctx context.Context, _ *accessv1.ListMyOrganizationsRequest) (*accessv1.ListMyOrganizationsResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	found, err := s.access.Of(ctx, who.AppID, who.UserID)
	if err != nil {
		return nil, err
	}
	return &accessv1.ListMyOrganizationsResponse{Organizations: membershipsToProto(found.Organizations)}, nil
}

// callerAndOrg reads the caller's app and an organization ID, which names
// none unless it is one.
func callerAndOrg(ctx context.Context, rawOrg string) (appID, orgID uuid.UUID, err error) {
	if appID, err = CallerApp(ctx); err != nil {
		return appID, orgID, err
	}
	if orgID, err = uuid.Parse(rawOrg); err != nil {
		return appID, orgID, org.ErrNotFound
	}
	return appID, orgID, nil
}

func callerOrgAndUser(ctx context.Context, rawOrg, rawUser string) (appID, orgID, userID uuid.UUID, err error) {
	if appID, orgID, err = callerAndOrg(ctx, rawOrg); err != nil {
		return appID, orgID, userID, err
	}
	userID, err = user.ParseID(rawUser)
	return appID, orgID, userID, err
}

func organizationToProto(o *org.Organization) *accessv1.Organization {
	return &accessv1.Organization{OrganizationId: o.ID().String(), Name: o.Name(), CreateTime: timestamppb.New(o.CreatedAt())}
}

func memberToProto(m org.Member) *accessv1.Member {
	return &accessv1.Member{UserId: m.UserID.String(), Roles: m.Roles, JoinTime: timestamppb.New(m.JoinedAt)}
}

func membershipsToProto(all []org.Membership) []*accessv1.Membership {
	out := make([]*accessv1.Membership, len(all))
	for i, m := range all {
		out[i] = &accessv1.Membership{Organization: organizationToProto(m.Organization), Roles: m.Roles}
	}
	return out
}
