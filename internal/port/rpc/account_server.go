package rpc

import (
	"context"
	"maps"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// OwnAccount are the use cases of a signed-in user's account; see
// accounts.Service.
type OwnAccount interface {
	Profile(ctx context.Context, who session.Identity) (*user.User, error)
	UpdateProfile(ctx context.Context, who session.Identity, change accounts.ProfileChange) (*user.User, error)
	SetUsername(ctx context.Context, who session.Identity, username, password string) (*user.User, error)
	UsernamePolicy(ctx context.Context, who session.Identity) (user.UsernamePolicy, error)
	ChangePassword(ctx context.Context, who session.Identity, c accounts.PasswordChange) error
	ChangeEmail(ctx context.Context, who session.Identity, c accounts.EmailChange) error
	ChangePhone(ctx context.Context, who session.Identity, c accounts.PhoneChange) (codes.Sent, error)
	ConfirmOwnEmailChange(ctx context.Context, who session.Identity, token string) error
	ConfirmPhoneChange(ctx context.Context, who session.Identity, challengeID, code string) (*user.User, error)
	Delete(ctx context.Context, who session.Identity, password string) error
	FactorStatus(ctx context.Context, who session.Identity) (accounts.FactorStatus, error)
	EnrollTOTP(ctx context.Context, who session.Identity, password string) (accounts.Enrollment, error)
	ConfirmTOTP(ctx context.Context, who session.Identity, code string) ([]string, error)
	DisableTOTP(ctx context.Context, who session.Identity, password string) error
	RegenerateRecoveryCodes(ctx context.Context, who session.Identity, password string) ([]string, error)
	ListPasskeys(ctx context.Context, who session.Identity) ([]*passkey.Passkey, error)
	BeginPasskey(ctx context.Context, who session.Identity, password string) (passkey.Request, error)
	CreatePasskey(ctx context.Context, who session.Identity, n accounts.NewPasskey) (*passkey.Passkey, error)
	DeletePasskey(ctx context.Context, who session.Identity, passkeyID, password string) error
	ListIdentities(ctx context.Context, who session.Identity) ([]*identity.Identity, error)
	RemoveIdentity(ctx context.Context, who session.Identity, identityID, password string) error
	History(ctx context.Context, who session.Identity, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error)
}

// OwnSessions are the use cases of a signed-in user's sessions; see
// sessions.Service.
type OwnSessions interface {
	OpenSessions(ctx context.Context, who session.Identity) ([]*session.Session, error)
	Revoke(ctx context.Context, who session.Identity, id uuid.UUID) error
	RevokeAll(ctx context.Context, who session.Identity) error
	SetPush(ctx context.Context, who session.Identity, p session.PushTarget) error
	PushRegistrations(ctx context.Context, who session.Identity) ([]session.PushRegistration, error)
	ClaimDeviceLogin(ctx context.Context, who session.Identity, code string) (sessions.ClaimedDeviceLogin, error)
	ApproveDeviceLogin(ctx context.Context, who session.Identity, code string, number int) (completion string, err error)
	RefuseDeviceLogin(ctx context.Context, who session.Identity, code string) error
}

// AccountServer implements AccountService for signed-in users.
type AccountServer struct {
	accountv1.UnimplementedAccountServiceServer
	account  OwnAccount
	sessions OwnSessions
}

// NewAccountServer serves AccountService with the account and session use
// cases.
func NewAccountServer(account OwnAccount, sessions OwnSessions) *AccountServer {
	return &AccountServer{account: account, sessions: sessions}
}

func (s *AccountServer) GetProfile(ctx context.Context, _ *accountv1.GetProfileRequest) (*userv1.User, error) {
	return s.own(ctx, func(who session.Identity) (*user.User, error) { return s.account.Profile(ctx, who) })
}

// own answers with the signed-in user as get returns them, and with what only
// they are told.
func (s *AccountServer) own(ctx context.Context, get func(who session.Identity) (*user.User, error)) (*userv1.User, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	// The policy comes first, so that no change that get makes is answered with
	// the failure to read it.
	policy, err := s.account.UsernamePolicy(ctx, who)
	if err != nil {
		return nil, err
	}
	u, err := get(who)
	if err != nil {
		return nil, err
	}
	out := userToProto(u)
	if next := u.NextUsernameChange(policy); !next.IsZero() {
		out.NextUsernameChangeTime = timestamppb.New(next)
	}
	return out, nil
}

func (s *AccountServer) UpdateProfile(ctx context.Context, req *accountv1.UpdateProfileRequest) (*userv1.User, error) {
	change := accounts.ProfileChange{Picture: req.Picture}
	// An empty name cannot be told from one left out, and a client that sets
	// a picture alone does not mean to clear it.
	if name := req.GetDisplayName(); name != "" || req.Picture == nil {
		change.DisplayName = &name
	}
	return s.own(ctx, func(who session.Identity) (*user.User, error) { return s.account.UpdateProfile(ctx, who, change) })
}

func (s *AccountServer) SetUsername(ctx context.Context, req *accountv1.SetUsernameRequest) (*userv1.User, error) {
	return s.own(ctx, func(who session.Identity) (*user.User, error) {
		return s.account.SetUsername(ctx, who, req.GetUsername(), req.GetPassword())
	})
}

func (s *AccountServer) ClaimDeviceLogin(ctx context.Context, req *accountv1.ClaimDeviceLoginRequest) (*accountv1.ClaimedDeviceLogin, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.sessions.ClaimDeviceLogin(ctx, who, req.GetCode())
	if err != nil {
		return nil, err
	}
	numbers := make([]int32, len(l.Numbers))
	for i, n := range l.Numbers {
		numbers[i] = int32(n) //nolint:gosec // Two digits.
	}
	return &accountv1.ClaimedDeviceLogin{
		State: string(l.State), Method: string(l.Method), Device: deviceToProto(l.Device), SameNetwork: l.SameNetwork, Numbers: numbers,
		CreateTime: timestamppb.New(l.CreatedAt), ExpireTime: timestamppb.New(l.ExpiresAt),
	}, nil
}

func (s *AccountServer) ApproveDeviceLogin(ctx context.Context, req *accountv1.ApproveDeviceLoginRequest) (*accountv1.ApprovedDeviceLogin, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	completion, err := s.sessions.ApproveDeviceLogin(ctx, who, req.GetCode(), int(req.GetNumber()))
	if err != nil {
		return nil, err
	}
	return &accountv1.ApprovedDeviceLogin{Completion: completion}, nil
}

func (s *AccountServer) RefuseDeviceLogin(ctx context.Context, req *accountv1.RefuseDeviceLoginRequest) (*accountv1.RefuseDeviceLoginResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.RefuseDeviceLogin(ctx, who, req.GetCode()); err != nil {
		return nil, err
	}
	return &accountv1.RefuseDeviceLoginResponse{}, nil
}

func (s *AccountServer) ChangePhone(ctx context.Context, req *accountv1.ChangePhoneRequest) (*sessionv1.SentCode, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	sent, err := s.account.ChangePhone(ctx, who, accounts.PhoneChange{Phone: req.GetPhone(), Password: req.GetPassword()})
	if err != nil {
		return nil, err
	}
	return sentCodeToProto(sent), nil
}

func (s *AccountServer) ConfirmPhoneChange(ctx context.Context, req *accountv1.ConfirmPhoneChangeRequest) (*userv1.User, error) {
	return s.own(ctx, func(who session.Identity) (*user.User, error) {
		return s.account.ConfirmPhoneChange(ctx, who, req.GetChallengeId(), req.GetCode())
	})
}

func (s *AccountServer) ChangePassword(ctx context.Context, req *accountv1.ChangePasswordRequest) (*accountv1.ChangePasswordResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.ChangePassword(ctx, who, accounts.PasswordChange{
		Current: req.GetCurrentPassword(), New: req.GetNewPassword(),
	}); err != nil {
		return nil, err
	}
	return &accountv1.ChangePasswordResponse{}, nil
}

func (s *AccountServer) ChangeEmail(ctx context.Context, req *accountv1.ChangeEmailRequest) (*accountv1.ChangeEmailResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.ChangeEmail(ctx, who, accounts.EmailChange{
		NewEmail: req.GetNewEmail(), Password: req.GetPassword(),
	}); err != nil {
		return nil, err
	}
	return &accountv1.ChangeEmailResponse{}, nil
}

func (s *AccountServer) ConfirmOwnEmailChange(ctx context.Context, req *accountv1.ConfirmOwnEmailChangeRequest) (*accountv1.ConfirmOwnEmailChangeResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.ConfirmOwnEmailChange(ctx, who, req.GetToken()); err != nil {
		return nil, err
	}
	return &accountv1.ConfirmOwnEmailChangeResponse{}, nil
}

func (s *AccountServer) DeleteAccount(ctx context.Context, req *accountv1.DeleteAccountRequest) (*accountv1.DeleteAccountResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.Delete(ctx, who, req.GetPassword()); err != nil {
		return nil, err
	}
	return &accountv1.DeleteAccountResponse{}, nil
}

func (s *AccountServer) GetFactors(ctx context.Context, _ *accountv1.GetFactorsRequest) (*accountv1.Factors, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	f, err := s.account.FactorStatus(ctx, who)
	if err != nil {
		return nil, err
	}
	return &accountv1.Factors{Totp: f.TOTP, RecoveryCodesLeft: int32(f.RecoveryCodes)}, nil //nolint:gosec // There are ten at most.
}

func (s *AccountServer) EnrollTotp(ctx context.Context, req *accountv1.EnrollTotpRequest) (*accountv1.TotpEnrollment, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.account.EnrollTOTP(ctx, who, req.GetPassword())
	if err != nil {
		return nil, err
	}
	return &accountv1.TotpEnrollment{Secret: e.Secret, Uri: e.URI}, nil
}

func (s *AccountServer) ConfirmTotp(ctx context.Context, req *accountv1.ConfirmTotpRequest) (*accountv1.RecoveryCodes, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	codes, err := s.account.ConfirmTOTP(ctx, who, req.GetCode())
	if err != nil {
		return nil, err
	}
	return &accountv1.RecoveryCodes{Codes: codes}, nil
}

func (s *AccountServer) DisableTotp(ctx context.Context, req *accountv1.DisableTotpRequest) (*accountv1.DisableTotpResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.DisableTOTP(ctx, who, req.GetPassword()); err != nil {
		return nil, err
	}
	return &accountv1.DisableTotpResponse{}, nil
}

func (s *AccountServer) RegenerateRecoveryCodes(ctx context.Context, req *accountv1.RegenerateRecoveryCodesRequest) (*accountv1.RecoveryCodes, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	codes, err := s.account.RegenerateRecoveryCodes(ctx, who, req.GetPassword())
	if err != nil {
		return nil, err
	}
	return &accountv1.RecoveryCodes{Codes: codes}, nil
}

func (s *AccountServer) ListPasskeys(ctx context.Context, _ *accountv1.ListPasskeysRequest) (*accountv1.ListPasskeysResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.account.ListPasskeys(ctx, who)
	if err != nil {
		return nil, err
	}
	resp := &accountv1.ListPasskeysResponse{Passkeys: make([]*accountv1.Passkey, len(all))}
	for i, p := range all {
		resp.Passkeys[i] = passkeyToProto(p)
	}
	return resp, nil
}

func (s *AccountServer) BeginPasskeyRegistration(ctx context.Context, req *accountv1.BeginPasskeyRegistrationRequest) (*sessionv1.PasskeyRequest, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.account.BeginPasskey(ctx, who, req.GetPassword())
	if err != nil {
		return nil, err
	}
	return passkeyRequestToProto(r)
}

func (s *AccountServer) CreatePasskey(ctx context.Context, req *accountv1.CreatePasskeyRequest) (*accountv1.Passkey, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	credential, err := credentialJSON(req.GetCredential())
	if err != nil {
		return nil, err
	}
	p, err := s.account.CreatePasskey(ctx, who, accounts.NewPasskey{
		ChallengeID: req.GetChallengeId(), Credential: credential, Name: req.GetName(),
	})
	if err != nil {
		return nil, err
	}
	return passkeyToProto(p), nil
}

func (s *AccountServer) DeletePasskey(ctx context.Context, req *accountv1.DeletePasskeyRequest) (*accountv1.DeletePasskeyResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.DeletePasskey(ctx, who, req.GetPasskeyId(), req.GetPassword()); err != nil {
		return nil, err
	}
	return &accountv1.DeletePasskeyResponse{}, nil
}

func (s *AccountServer) ListIdentities(ctx context.Context, _ *accountv1.ListIdentitiesRequest) (*accountv1.ListIdentitiesResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.account.ListIdentities(ctx, who)
	if err != nil {
		return nil, err
	}
	resp := &accountv1.ListIdentitiesResponse{Identities: make([]*accountv1.Identity, len(all))}
	for i, linked := range all {
		resp.Identities[i] = &accountv1.Identity{
			IdentityId: linked.ID.String(), Provider: linked.Provider, Issuer: linked.Issuer, Email: linked.Email,
			CreateTime: timestamppb.New(linked.CreatedAt), UnionId: linked.UnionID(), OpenIds: maps.Clone(linked.OpenIDs),
		}
	}
	return resp, nil
}

func (s *AccountServer) DeleteIdentity(ctx context.Context, req *accountv1.DeleteIdentityRequest) (*accountv1.DeleteIdentityResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.account.RemoveIdentity(ctx, who, req.GetIdentityId(), req.GetPassword()); err != nil {
		return nil, err
	}
	return &accountv1.DeleteIdentityResponse{}, nil
}

func (s *AccountServer) ListSessions(ctx context.Context, _ *accountv1.ListSessionsRequest) (*accountv1.ListSessionsResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.sessions.OpenSessions(ctx, who)
	if err != nil {
		return nil, err
	}
	registrations, err := s.sessions.PushRegistrations(ctx, who)
	if err != nil {
		return nil, err
	}
	providers := make(map[uuid.UUID][]string, len(open))
	for _, r := range registrations {
		providers[r.SessionID] = append(providers[r.SessionID], string(r.Provider))
	}
	resp := &accountv1.ListSessionsResponse{Sessions: make([]*accountv1.Session, len(open))}
	for i, o := range open {
		resp.Sessions[i] = &accountv1.Session{
			SessionId:     o.ID().String(),
			CreateTime:    timestamppb.New(o.CreatedAt()),
			ExpireTime:    timestamppb.New(o.TokenExpiresAt()),
			Current:       o.ID() == who.SessionID,
			LastUsedTime:  timestamppb.New(o.LastUsedAt()),
			IpAddress:     o.Client().IP,
			UserAgent:     o.Client().UserAgent,
			Device:        deviceToProto(o.Device()),
			PushProviders: providers[o.ID()],
			AppId:         o.AppID().String(),
			SingleSignOn:  o.IsSignOn(),
		}
	}
	return resp, nil
}

func (s *AccountServer) RevokeSession(ctx context.Context, req *accountv1.RevokeSessionRequest) (*accountv1.RevokeSessionResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := session.ParseID(req.GetSessionId())
	if err != nil {
		return nil, err
	}
	if err := s.sessions.Revoke(ctx, who, id); err != nil {
		return nil, err
	}
	return &accountv1.RevokeSessionResponse{}, nil
}

func (s *AccountServer) RevokeAllSessions(ctx context.Context, _ *accountv1.RevokeAllSessionsRequest) (*accountv1.RevokeAllSessionsResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.RevokeAll(ctx, who); err != nil {
		return nil, err
	}
	return &accountv1.RevokeAllSessionsResponse{}, nil
}

func (s *AccountServer) SetPushToken(ctx context.Context, req *accountv1.SetPushTokenRequest) (*accountv1.SetPushTokenResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.SetPush(ctx, who, session.PushTarget{
		Provider: session.PushProvider(req.GetProvider()), Token: req.GetToken(),
		Environment: session.PushEnvironment(req.GetEnvironment()),
	}); err != nil {
		return nil, err
	}
	return &accountv1.SetPushTokenResponse{}, nil
}

func (s *AccountServer) ListEvents(ctx context.Context, req *accountv1.ListEventsRequest) (*accountv1.ListEventsResponse, error) {
	who, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	before, err := pageToken(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	events, next, err := s.account.History(ctx, who, before, int(req.GetPageSize()))
	if err != nil {
		return nil, err
	}
	return &accountv1.ListEventsResponse{Events: eventsToProto(events), NextPageToken: nextToken(next)}, nil
}
