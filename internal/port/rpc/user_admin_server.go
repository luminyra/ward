package rpc

import (
	"context"
	"maps"
	"uuid"

	"github.com/luminyra/veto"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// UserAdmin are the operator's use cases on users; see accounts.Operator.
type UserAdmin interface {
	Create(ctx context.Context, n accounts.NewUser) (*user.User, error)
	List(ctx context.Context, q accounts.UserQuery) ([]*user.User, uuid.UUID, error)
	Get(ctx context.Context, appID, userID uuid.UUID) (*user.User, error)
	Update(ctx context.Context, appID, userID uuid.UUID, change accounts.ProfileChange) (*user.User, error)
	Disable(ctx context.Context, appID, userID uuid.UUID, why user.Disabling) (*user.User, error)
	SetPassword(ctx context.Context, appID, userID uuid.UUID, password string) (*user.User, error)
	Enable(ctx context.Context, appID, userID uuid.UUID) (*user.User, error)
	ResetFactors(ctx context.Context, appID, userID uuid.UUID) (*user.User, error)
	Delete(ctx context.Context, appID, userID uuid.UUID) error
	History(ctx context.Context, appID, userID, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error)
	ImportIdentity(ctx context.Context, appID, userID uuid.UUID, i accounts.ImportedIdentity) (*identity.Identity, error)
	ListIdentities(ctx context.Context, appID, userID uuid.UUID) ([]*identity.Identity, error)
}

// UserAdminServer implements UserAdminService, the operator's management of
// users. Malformed IDs are reported as unknown apps and users.
type UserAdminServer struct {
	userv1.UnimplementedUserAdminServiceServer
	users UserAdmin
	cases ReportCases
}

// NewUserAdminServer serves UserAdminService with the operator's use cases.
func NewUserAdminServer(users UserAdmin, cases ReportCases) *UserAdminServer {
	return &UserAdminServer{users: users, cases: cases}
}

func (s *UserAdminServer) CreateUser(ctx context.Context, req *userv1.CreateUserRequest) (*userv1.User, error) {
	appID, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	u, err := s.users.Create(ctx, accounts.NewUser{
		AppID: appID, Email: req.GetEmail(), DisplayName: req.GetDisplayName(), Picture: req.GetPicture(),
		EmailVerified: req.GetEmailVerified(), PasswordHash: req.GetPasswordHash(), Password: req.GetPassword(),
		Username: req.GetUsername(), Phone: req.GetPhone(), PhoneVerified: req.GetPhoneVerified(),
		Identities: importedIdentities(req.GetIdentities()),
	})
	if err != nil {
		return nil, err
	}
	return userToProto(u), nil
}

func (s *UserAdminServer) ListUsers(ctx context.Context, req *userv1.ListUsersRequest) (*userv1.ListUsersResponse, error) {
	appID, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	q := accounts.UserQuery{AppID: appID, Identifier: req.GetIdentifier(), Size: int(req.GetPageSize())}
	if q.After, err = pageToken(req.GetPageToken()); err != nil {
		return nil, err
	}
	users, next, err := s.users.List(ctx, q)
	if err != nil {
		return nil, err
	}
	resp := &userv1.ListUsersResponse{Users: make([]*userv1.User, len(users))}
	for i, u := range users {
		resp.Users[i] = userToProto(u)
	}
	resp.NextPageToken = nextToken(next)
	return resp, nil
}

func (s *UserAdminServer) GetAppUser(ctx context.Context, req *userv1.GetAppUserRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), s.users.Get)
}

func (s *UserAdminServer) UpdateAppUser(ctx context.Context, req *userv1.UpdateAppUserRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), func(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
		return s.users.Update(ctx, appID, userID, accounts.ProfileChange{DisplayName: req.DisplayName, Picture: req.Picture})
	})
}

func (s *UserAdminServer) DisableUser(ctx context.Context, req *userv1.DisableUserRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), func(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
		why := user.Disabling{Reason: req.GetReason()}
		if end := req.GetEndTime(); end != nil {
			why.Until = end.AsTime()
		}
		return s.users.Disable(ctx, appID, userID, why)
	})
}

func (s *UserAdminServer) EnableUser(ctx context.Context, req *userv1.EnableUserRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), s.users.Enable)
}

func (s *UserAdminServer) SetPassword(ctx context.Context, req *userv1.SetPasswordRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), func(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
		return s.users.SetPassword(ctx, appID, userID, req.GetPassword())
	})
}

func (s *UserAdminServer) ResetFactors(ctx context.Context, req *userv1.ResetFactorsRequest) (*userv1.User, error) {
	return oneUser(ctx, req.GetAppId(), req.GetUserId(), s.users.ResetFactors)
}

func (s *UserAdminServer) DeleteUser(ctx context.Context, req *userv1.DeleteUserRequest) (*userv1.DeleteUserResponse, error) {
	appID, userID, err := userIDs(req.GetAppId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err := s.users.Delete(ctx, appID, userID); err != nil {
		return nil, err
	}
	return &userv1.DeleteUserResponse{}, nil
}

func (s *UserAdminServer) ImportIdentity(ctx context.Context, req *userv1.ImportIdentityRequest) (*userv1.UserIdentity, error) {
	appID, userID, err := userIDs(req.GetAppId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	linked, err := s.users.ImportIdentity(ctx, appID, userID, importedIdentity(req.GetIdentity()))
	if err != nil {
		return nil, err
	}
	return userIdentityToProto(linked), nil
}

func (s *UserAdminServer) ListAppUserIdentities(ctx context.Context, req *userv1.ListAppUserIdentitiesRequest) (*userv1.ListUserIdentitiesResponse, error) {
	appID, userID, err := userIDs(req.GetAppId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	all, err := s.users.ListIdentities(ctx, appID, userID)
	if err != nil {
		return nil, err
	}
	return userIdentitiesToProto(all), nil
}

func importedIdentity(i *userv1.ImportedIdentity) accounts.ImportedIdentity {
	return accounts.ImportedIdentity{
		Provider: i.GetProvider(), Subject: i.GetSubject(), UnionID: i.GetUnionId(), OpenIDs: i.GetOpenIds(), Email: i.GetEmail(),
	}
}

func importedIdentities(all []*userv1.ImportedIdentity) []accounts.ImportedIdentity {
	if len(all) == 0 {
		return nil
	}
	out := make([]accounts.ImportedIdentity, len(all))
	for k, i := range all {
		out[k] = importedIdentity(i)
	}
	return out
}

func userIdentityToProto(i *identity.Identity) *userv1.UserIdentity {
	return &userv1.UserIdentity{
		IdentityId: i.ID.String(), Provider: i.Provider, Issuer: i.Issuer, Subject: i.Subject, Email: i.Email,
		UnionId: i.UnionID(), OpenIds: maps.Clone(i.OpenIDs), CreateTime: timestamppb.New(i.CreatedAt),
	}
}

func userIdentitiesToProto(all []*identity.Identity) *userv1.ListUserIdentitiesResponse {
	resp := &userv1.ListUserIdentitiesResponse{Identities: make([]*userv1.UserIdentity, len(all))}
	for k, i := range all {
		resp.Identities[k] = userIdentityToProto(i)
	}
	return resp
}

// oneUser answers a method that acts on one user with the user it returns.
func oneUser(ctx context.Context, rawApp, rawUser string,
	act func(ctx context.Context, appID, userID uuid.UUID) (*user.User, error)) (*userv1.User, error) {
	appID, userID, err := userIDs(rawApp, rawUser)
	if err != nil {
		return nil, err
	}
	u, err := act(ctx, appID, userID)
	if err != nil {
		return nil, err
	}
	return userToProto(u), nil
}

func userIDs(rawApp, rawUser string) (appID, userID uuid.UUID, err error) {
	if appID, err = app.ParseID(rawApp); err != nil {
		return appID, userID, err
	}
	userID, err = user.ParseID(rawUser)
	return appID, userID, err
}

func (s *UserAdminServer) ListUserEvents(ctx context.Context, req *userv1.ListUserEventsRequest) (*userv1.ListUserEventsResponse, error) {
	appID, userID, err := userIDs(req.GetAppId(), req.GetUserId())
	if err != nil {
		return nil, err
	}
	before, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	events, next, err := s.users.History(ctx, appID, userID, before, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	return &userv1.ListUserEventsResponse{Events: eventsToProto(events), NextPageToken: nextToken(next)}, nil
}

// pageToken reads the ID that ends the previous page, or zero when there is
// none.
func pageToken(t string) (uuid.UUID, error) {
	if t == "" {
		return uuid.UUID{}, nil
	}
	id, err := uuid.Parse(t)
	if err != nil {
		return uuid.UUID{}, veto.Field("page_token", t, func(string) error {
			return veto.Fail("INVALID", "must be a next_page_token from an earlier call")
		})
	}
	return id, nil
}

// nextToken is the page token after next, or empty after the last page.
func nextToken(next uuid.UUID) string {
	if next == (uuid.UUID{}) {
		return ""
	}
	return next.String()
}
