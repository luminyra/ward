package rpc

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
)

var ada = user.Restore(uuid.NewV7(), shop.PoolID(),
	[]user.Claim{{Identifier: user.RestoreEmail("ada@example.test").Identifier()}}, "Ada", "hash", user.Active, time.Now())

// ownAccount implements OwnAccount, OwnSessions and UserAdmin over a spy.
type ownAccount struct {
	*spy
	sessions []*session.Session
	// registrations are the push tokens of sessions.
	registrations []session.PushRegistration
	next          uuid.UUID
}

func (o ownAccount) Profile(_ context.Context, who session.Identity) (*user.User, error) {
	return ada, o.record("Profile", who)
}

func (o ownAccount) UpdateProfile(_ context.Context, who session.Identity, change accounts.ProfileChange) (*user.User, error) {
	return ada, o.record("UpdateProfile", who, change)
}

func (o ownAccount) SetUsername(_ context.Context, who session.Identity, username, password string) (*user.User, error) {
	return ada, o.record("SetUsername", who, username, password)
}

// The policy makes nobody wait a year who did not choose a username.
func (o ownAccount) UsernamePolicy(context.Context, session.Identity) (user.UsernamePolicy, error) {
	return user.UsernamePolicy{ChangeInterval: 365 * 24 * time.Hour}, nil
}

func (o ownAccount) ChangePassword(_ context.Context, who session.Identity, c accounts.PasswordChange) error {
	return o.record("ChangePassword", who, c)
}

func (o ownAccount) ConfirmOwnEmailChange(_ context.Context, who session.Identity, token string) error {
	return o.record("ConfirmOwnEmailChange", who, token)
}

func (o ownAccount) ChangeEmail(_ context.Context, who session.Identity, c accounts.EmailChange) error {
	return o.record("ChangeEmail", who, c)
}

func (o ownAccount) Delete(ctx context.Context, who session.Identity, password string) error {
	return o.record("Delete", who, password)
}

func (o ownAccount) FactorStatus(_ context.Context, who session.Identity) (accounts.FactorStatus, error) {
	return accounts.FactorStatus{TOTP: true, RecoveryCodes: 9}, o.record("FactorStatus", who)
}

func (o ownAccount) EnrollTOTP(_ context.Context, who session.Identity, password string) (accounts.Enrollment, error) {
	return accounts.Enrollment{Secret: "SECRET", URI: "otpauth://totp/x"}, o.record("EnrollTOTP", who, password)
}

func (o ownAccount) ConfirmTOTP(_ context.Context, who session.Identity, code string) ([]string, error) {
	return []string{"aaaaa-bbbbb"}, o.record("ConfirmTOTP", who, code)
}

func (o ownAccount) DisableTOTP(_ context.Context, who session.Identity, password string) error {
	return o.record("DisableTOTP", who, password)
}

func (o ownAccount) RegenerateRecoveryCodes(_ context.Context, who session.Identity, password string) ([]string, error) {
	return []string{"ccccc-ddddd"}, o.record("RegenerateRecoveryCodes", who, password)
}

func (o ownAccount) OpenSessions(_ context.Context, who session.Identity) ([]*session.Session, error) {
	return o.sessions, o.record("OpenSessions", who)
}

func (o ownAccount) Revoke(_ context.Context, who session.Identity, id uuid.UUID) error {
	return o.record("Revoke", who, id)
}

func (o ownAccount) RevokeAll(_ context.Context, who session.Identity) error {
	return o.record("RevokeAll", who)
}

func (o ownAccount) SetPush(_ context.Context, who session.Identity, p session.PushTarget) error {
	return o.record("SetPush", who, p)
}

func (o ownAccount) PushRegistrations(context.Context, session.Identity) ([]session.PushRegistration, error) {
	return o.registrations, nil
}

// pushes implements PushTargets over a spy.
type pushes struct {
	*spy
	targets []sessions.PushTarget
}

func (p pushes) PushTargets(_ context.Context, appID, userID uuid.UUID) ([]sessions.PushTarget, error) {
	return p.targets, p.record("PushTargets", appID, userID)
}

func (p pushes) UnregisterPush(_ context.Context, appID uuid.UUID, provider session.PushProvider, token string) error {
	return p.record("UnregisterPush", appID, provider, token)
}

var happened = []*activity.Event{{
	ID: uuid.NewV7(), Kind: activity.SignedIn, At: time.Unix(1, 0),
	Client: activity.Client{IP: "203.0.113.7", UserAgent: "browser"},
}}

func (o ownAccount) History(_ context.Context, who session.Identity, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error) {
	return happened, o.next, o.record("History", who, before, size)
}

// operatorUsers implements UserAdmin over a spy.
type operatorUsers struct {
	*spy
	next uuid.UUID
}

func (o operatorUsers) Create(_ context.Context, n accounts.NewUser) (*user.User, error) {
	return ada, o.record("CreateUser", n)
}

func (o operatorUsers) List(_ context.Context, q accounts.UserQuery) ([]*user.User, uuid.UUID, error) {
	return []*user.User{ada}, o.next, o.record("List", q)
}

func (o operatorUsers) Get(_ context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return ada, o.record("Get", appID, userID)
}

func (o operatorUsers) Update(_ context.Context, appID, userID uuid.UUID, change accounts.ProfileChange) (*user.User, error) {
	return ada, o.record("Update", appID, userID, change)
}

func (o operatorUsers) Disable(_ context.Context, appID, userID uuid.UUID, why user.Disabling) (*user.User, error) {
	return ada, o.record("Disable", appID, userID, why)
}

func (o operatorUsers) SetPassword(ctx context.Context, appID, userID uuid.UUID, _ string) (*user.User, error) {
	return o.Enable(ctx, appID, userID)
}

func (o operatorUsers) Enable(_ context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return ada, o.record("Enable", appID, userID)
}

func (o operatorUsers) ResetFactors(_ context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return ada, o.record("ResetFactors", appID, userID)
}

func (o operatorUsers) Delete(_ context.Context, appID, userID uuid.UUID) error {
	return o.record("DeleteUser", appID, userID)
}

func (o operatorUsers) History(_ context.Context, appID, userID, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error) {
	return happened, o.next, o.record("History", appID, userID, before, size)
}

// expect checks that call reached the use case named want.
func expect(t *testing.T, used *spy, want string, err error) {
	t.Helper()
	if err != nil || used.call != want {
		t.Errorf("got %v after calling %q, want %q", err, used.call, want)
	}
}

func TestAccountServer(t *testing.T) {
	used := &spy{}
	current := session.Restore(signedInAs.SessionID, signedInAs.AppID, signedInAs.UserID, time.Now(), time.Now().Add(time.Hour), nil, [32]byte{}, time.Now())
	other := session.Restore(uuid.NewV7(), signedInAs.AppID, signedInAs.UserID, time.Now(), time.Now().Add(time.Hour), nil, [32]byte{1}, time.Now())
	other.SetDevice(session.Device{ID: "d-1", Platform: session.Android, Name: "Pixel", Model: "Pixel 9", AppVersion: "1.2"})
	own := ownAccount{spy: used, sessions: []*session.Session{current, other}, registrations: []session.PushRegistration{
		{SessionID: other.ID(), Provider: session.APNs, Token: "a"},
		{SessionID: other.ID(), Provider: session.APNsVoIP, Token: "v"},
	}}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	got, err := serve(t, md, accountv1.AccountService_GetProfile_FullMethodName, s.GetProfile, &accountv1.GetProfileRequest{})
	expect(t, used, "Profile", err)
	if got.GetUserId() != ada.ID().String() || got.GetEmail() != "ada@example.test" || got.GetDisplayName() != "Ada" || got.GetDisabled() {
		t.Fatalf("profile %v", got)
	}
	// A client that knows no pictures changes the name alone, as ever, and one
	// that sends a picture alone keeps the name.
	for _, tc := range []struct {
		req  *accountv1.UpdateProfileRequest
		want accounts.ProfileChange
	}{
		{&accountv1.UpdateProfileRequest{DisplayName: "A"}, accounts.ProfileChange{DisplayName: new("A")}},
		{&accountv1.UpdateProfileRequest{}, accounts.ProfileChange{DisplayName: new("")}},
		{&accountv1.UpdateProfileRequest{Picture: new("a.png")}, accounts.ProfileChange{Picture: new("a.png")}},
		{&accountv1.UpdateProfileRequest{DisplayName: "A", Picture: new("")}, accounts.ProfileChange{DisplayName: new("A"), Picture: new("")}},
	} {
		_, err = serve(t, md, accountv1.AccountService_UpdateProfile_FullMethodName, s.UpdateProfile, tc.req)
		expect(t, used, "UpdateProfile", err)
		if !reflect.DeepEqual(used.args, []any{signedInAs, tc.want}) {
			t.Fatalf("%v: args %v", tc.req, used.args)
		}
	}
	named, err := serve(t, md, accountv1.AccountService_SetUsername_FullMethodName, s.SetUsername,
		&accountv1.SetUsernameRequest{Username: "countess", Password: "pw"})
	expect(t, used, "SetUsername", err)
	if named.GetUserId() != ada.ID().String() || !slices.Equal(used.args, []any{signedInAs, "countess", "pw"}) {
		t.Fatalf("got %v from %v", named, used.args)
	}
	_, err = serve(t, md, accountv1.AccountService_ChangePassword_FullMethodName, s.ChangePassword,
		&accountv1.ChangePasswordRequest{CurrentPassword: "old", NewPassword: "new"})
	expect(t, used, "ChangePassword", err)
	if !slices.Equal(used.args, []any{signedInAs, accounts.PasswordChange{Current: "old", New: "new"}}) {
		t.Fatalf("args %v", used.args)
	}
	_, err = serve(t, md, accountv1.AccountService_ChangeEmail_FullMethodName, s.ChangeEmail,
		&accountv1.ChangeEmailRequest{NewEmail: "new@example.test", Password: "pw"})
	expect(t, used, "ChangeEmail", err)
	_, err = serve(t, md, accountv1.AccountService_ConfirmOwnEmailChange_FullMethodName, s.ConfirmOwnEmailChange,
		&accountv1.ConfirmOwnEmailChangeRequest{Token: "tok"})
	expect(t, used, "ConfirmOwnEmailChange", err)
	_, err = serve(t, md, accountv1.AccountService_DeleteAccount_FullMethodName, s.DeleteAccount, &accountv1.DeleteAccountRequest{Password: "pw"})
	expect(t, used, "Delete", err)
	listed, err := serve(t, md, accountv1.AccountService_ListSessions_FullMethodName, s.ListSessions, &accountv1.ListSessionsRequest{})
	expect(t, used, "OpenSessions", err)
	if got := listed.GetSessions()[0].GetAppId(); got != signedInAs.AppID.String() {
		t.Fatalf("app_id %q", got)
	}
	// A session ends when its refresh token does, not at the end of its
	// longest life.
	if got := listed.GetSessions()[0].GetExpireTime().AsTime(); !got.Equal(current.TokenExpiresAt()) {
		t.Fatalf("expire_time %v, want %v", got, current.TokenExpiresAt())
	}
	if len(listed.GetSessions()) != 2 || !listed.GetSessions()[0].GetCurrent() || listed.GetSessions()[1].GetCurrent() {
		t.Fatalf("sessions %v", listed)
	}
	if browser, phone := listed.GetSessions()[0], listed.GetSessions()[1]; browser.GetDevice().GetPlatform() != "" || len(browser.GetPushProviders()) != 0 ||
		phone.GetDevice().GetDeviceId() != "d-1" || phone.GetDevice().GetPlatform() != "android" || phone.GetDevice().GetName() != "Pixel" ||
		phone.GetDevice().GetModel() != "Pixel 9" || phone.GetDevice().GetAppVersion() != "1.2" || !slices.Equal(phone.GetPushProviders(), []string{"apns", "apns_voip"}) {
		t.Fatalf("devices %v", listed)
	}
	_, err = serve(t, md, accountv1.AccountService_SetPushToken_FullMethodName, s.SetPushToken,
		&accountv1.SetPushTokenRequest{Provider: "apns", Token: "abc", Environment: "sandbox"})
	expect(t, used, "SetPush", err)
	if !slices.Equal(used.args, []any{signedInAs, session.PushTarget{Provider: session.APNs, Token: "abc", Environment: session.Sandbox}}) {
		t.Fatalf("args %v", used.args)
	}
	_, err = serve(t, md, accountv1.AccountService_RevokeSession_FullMethodName, s.RevokeSession,
		&accountv1.RevokeSessionRequest{SessionId: other.ID().String()})
	expect(t, used, "Revoke", err)
	_, err = serve(t, md, accountv1.AccountService_RevokeSession_FullMethodName, s.RevokeSession,
		&accountv1.RevokeSessionRequest{SessionId: "nope"})
	if code(err) != codes.NotFound {
		t.Fatalf("a malformed session: %v", err)
	}
	_, err = serve(t, md, accountv1.AccountService_RevokeAllSessions_FullMethodName, s.RevokeAllSessions, &accountv1.RevokeAllSessionsRequest{})
	expect(t, used, "RevokeAll", err)

	for domain, public := range map[error]error{
		user.ErrWrongPassword:         errPassword,
		user.ErrNotFound:              errUserNotFound,
		session.ErrNotFound:           errNoSession,
		session.ErrInvalidAccessToken: errAccessToken,
		app.ErrNoEmailChange:          errNoEmailChange,
	} {
		used.err = domain
		_, err := serve(t, md, accountv1.AccountService_GetProfile_FullMethodName, s.GetProfile, &accountv1.GetProfileRequest{})
		if !errors.Is(err, public) {
			t.Errorf("%v: got %v", domain, err)
		}
	}

	// Every method passes its use case's failure on, and refuses a caller
	// who is not signed in even without the middleware.
	used.err = errors.New("database down")
	calls := map[string]func(context.Context) error{
		"GetProfile": func(ctx context.Context) error { _, err := s.GetProfile(ctx, nil); return err },
		"UpdateProfile": func(ctx context.Context) error {
			_, err := s.UpdateProfile(ctx, &accountv1.UpdateProfileRequest{})
			return err
		},
		"SetUsername":           func(ctx context.Context) error { _, err := s.SetUsername(ctx, nil); return err },
		"ChangePassword":        func(ctx context.Context) error { _, err := s.ChangePassword(ctx, nil); return err },
		"ChangeEmail":           func(ctx context.Context) error { _, err := s.ChangeEmail(ctx, nil); return err },
		"ConfirmOwnEmailChange": func(ctx context.Context) error { _, err := s.ConfirmOwnEmailChange(ctx, nil); return err },
		"DeleteAccount":         func(ctx context.Context) error { _, err := s.DeleteAccount(ctx, nil); return err },
		"ListSessions":          func(ctx context.Context) error { _, err := s.ListSessions(ctx, nil); return err },
		"RevokeSession": func(ctx context.Context) error {
			_, err := s.RevokeSession(ctx, &accountv1.RevokeSessionRequest{SessionId: uuid.NewV7().String()})
			return err
		},
		"RevokeAllSessions": func(ctx context.Context) error { _, err := s.RevokeAllSessions(ctx, nil); return err },
		"SetPushToken":      func(ctx context.Context) error { _, err := s.SetPushToken(ctx, nil); return err },
	}
	ctx, err := testAuth("").identify(t.Context(), "Bearer "+userToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range calls {
		if err := call(ctx); !errors.Is(err, used.err) {
			t.Errorf("%s: got %v", name, err)
		}
		before := used.calls
		if err := call(t.Context()); !errors.Is(err, errCredentials) || used.calls != before {
			t.Errorf("%s anonymously: got %v", name, err)
		}
	}
}

func TestGetUser(t *testing.T) {
	used := &spy{}
	s := NewUserServer(used, operatorUsers{spy: used}, nil, nil)
	id := uuid.NewV7()
	get := func(md metadata.MD, userID string) (*userv1.User, error) {
		return serve(t, md, userv1.UserService_GetUser_FullMethodName, s.GetUser, &userv1.GetUserRequest{UserId: userID})
	}
	got, err := get(bearer("sk_backend"), id.String())
	expect(t, used, "Get", err)
	if got.GetUserId() != ada.ID().String() || !slices.Equal(used.args, []any{backendApp.ID(), id}) {
		t.Fatalf("got %v from %v", got, used.args)
	}
	if _, err := get(bearer("sk_backend"), "nope"); !errors.Is(err, errUserNotFound) {
		t.Fatalf("a malformed ID: %v", err)
	}
	used.err = user.ErrNotFound
	if _, err := get(bearer("sk_backend"), id.String()); !errors.Is(err, errUserNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.GetUser(t.Context(), &userv1.GetUserRequest{UserId: id.String()}); !errors.Is(err, errUnknownApp) {
		t.Fatalf("without an app: %v", err)
	}
	if _, err := s.ConfirmEmailChange(t.Context(), nil); !errors.Is(err, errUnknownApp) {
		t.Fatalf("without an app: %v", err)
	}
}

func TestUpdateUser(t *testing.T) {
	used := &spy{}
	s := NewUserServer(used, operatorUsers{spy: used}, nil, nil)
	update := func(md metadata.MD, userID string) (*userv1.User, error) {
		return serve(t, md, userv1.UserService_UpdateUser_FullMethodName, s.UpdateUser, &userv1.UpdateUserRequest{UserId: userID, Picture: new("a.png")})
	}
	got, err := update(bearer("sk_backend"), ada.ID().String())
	expect(t, used, "Update", err)
	if got.GetUserId() != ada.ID().String() || !reflect.DeepEqual(used.args, []any{backendApp.ID(), ada.ID(), accounts.ProfileChange{Picture: new("a.png")}}) {
		t.Fatalf("got %v from %v", got, used.args)
	}
	before := used.calls
	for name, md := range map[string]metadata.MD{"browser": shopBrowser(), "user": bearer(userToken)} {
		if _, err := update(md, ada.ID().String()); code(err) != codes.Unauthenticated && code(err) != codes.PermissionDenied || used.calls != before {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := update(bearer("sk_backend"), "nope"); !errors.Is(err, errUserNotFound) {
		t.Fatalf("a malformed ID: %v", err)
	}
	used.err = user.ErrNotFound
	if _, err := update(bearer("sk_backend"), ada.ID().String()); !errors.Is(err, errUserNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.UpdateUser(t.Context(), &userv1.UpdateUserRequest{UserId: ada.ID().String()}); !errors.Is(err, errUnknownApp) {
		t.Fatalf("without an app: %v", err)
	}
}

func TestPushTargets(t *testing.T) {
	used := &spy{}
	set := time.Unix(100, 0)
	phone := session.Restore(uuid.NewV7(), backendApp.ID(), ada.ID(), time.Now(), time.Now().Add(time.Hour), nil, [32]byte{}, time.Now())
	phone.SetDevice(session.Device{ID: "d-1", Platform: session.IOS})
	s := NewUserServer(used, nil, pushes{spy: used, targets: []sessions.PushTarget{{Session: phone,
		SessionID: phone.ID(), SetAt: set,
		Provider: session.APNsVoIP, Token: "abc", Environment: session.Production}}}, nil)
	backend := bearer("sk_backend")

	listed, err := serve(t, backend, userv1.UserService_ListPushTargets_FullMethodName, s.ListPushTargets,
		&userv1.ListPushTargetsRequest{UserId: ada.ID().String()})
	expect(t, used, "PushTargets", err)
	got := listed.GetPushTargets()
	if len(got) != 1 || got[0].GetSessionId() != phone.ID().String() || got[0].GetDevice().GetDeviceId() != "d-1" ||
		got[0].GetDevice().GetPlatform() != "ios" || got[0].GetProvider() != "apns_voip" || got[0].GetToken() != "abc" ||
		got[0].GetEnvironment() != "production" || !got[0].GetUpdateTime().AsTime().Equal(set) ||
		!slices.Equal(used.args, []any{backendApp.ID(), ada.ID()}) {
		t.Fatalf("got %v from %v", listed, used.args)
	}
	_, err = serve(t, backend, userv1.UserService_UnregisterPushToken_FullMethodName, s.UnregisterPushToken,
		&userv1.UnregisterPushTokenRequest{Provider: "fcm", Token: "gone"})
	expect(t, used, "UnregisterPush", err)
	if !slices.Equal(used.args, []any{backendApp.ID(), session.FCM, "gone"}) {
		t.Fatalf("args %v", used.args)
	}

	// Only a backend may call them.
	for name, md := range map[string]metadata.MD{"browser": shopBrowser(), "user": bearer(userToken)} {
		if _, err := serve(t, md, userv1.UserService_ListPushTargets_FullMethodName, s.ListPushTargets,
			&userv1.ListPushTargetsRequest{UserId: ada.ID().String()}); code(err) != codes.Unauthenticated && code(err) != codes.PermissionDenied {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := serve(t, backend, userv1.UserService_ListPushTargets_FullMethodName, s.ListPushTargets,
		&userv1.ListPushTargetsRequest{UserId: "nope"}); !errors.Is(err, errUserNotFound) {
		t.Fatalf("a malformed ID: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := serve(t, backend, userv1.UserService_ListPushTargets_FullMethodName, s.ListPushTargets,
		&userv1.ListPushTargetsRequest{UserId: ada.ID().String()}); code(err) != codes.Internal {
		t.Fatalf("got %v", err)
	}
	if _, err := serve(t, backend, userv1.UserService_UnregisterPushToken_FullMethodName, s.UnregisterPushToken,
		&userv1.UnregisterPushTokenRequest{}); code(err) != codes.Internal {
		t.Fatalf("got %v", err)
	}
	for name, call := range map[string]func() error{
		"ListPushTargets":     func() error { _, err := s.ListPushTargets(t.Context(), nil); return err },
		"UnregisterPushToken": func() error { _, err := s.UnregisterPushToken(t.Context(), nil); return err },
	} {
		if err := call(); !errors.Is(err, errUnknownApp) {
			t.Errorf("%s without an app: %v", name, err)
		}
	}
}

func TestUserAdminServer(t *testing.T) {
	used := &spy{}
	next := uuid.NewV7()
	s := NewUserAdminServer(operatorUsers{spy: used, next: next}, nil)
	ctx := t.Context()
	appID, userID := shop.ID().String(), ada.ID().String()

	listed, err := s.ListUsers(ctx, &userv1.ListUsersRequest{AppId: appID, Identifier: "ada@example.test", PageSize: 10, PageToken: next.String()})
	expect(t, used, "List", err)
	want := accounts.UserQuery{AppID: shop.ID(), Identifier: "ada@example.test", Size: 10, After: next}
	if len(listed.GetUsers()) != 1 || listed.GetNextPageToken() != next.String() || used.args[0] != want {
		t.Fatalf("got %v from %v", listed, used.args)
	}
	last, err := NewUserAdminServer(operatorUsers{spy: used}, nil).ListUsers(ctx, &userv1.ListUsersRequest{AppId: appID})
	if err != nil || last.GetNextPageToken() != "" {
		t.Fatalf("the last page: %v, %v", last, err)
	}
	if _, err := s.ListUsers(ctx, &userv1.ListUsersRequest{AppId: appID, PageToken: "nope"}); err == nil {
		t.Fatal("a garbled page token was accepted")
	}

	created, err := s.CreateUser(ctx, &userv1.CreateUserRequest{
		AppId: appID, Email: "ada@example.test", DisplayName: "Ada", EmailVerified: true, PasswordHash: "stored hash", Picture: "a.png",
	})
	expect(t, used, "CreateUser", err)
	imported := accounts.NewUser{AppID: shop.ID(), Email: "ada@example.test", DisplayName: "Ada", EmailVerified: true, PasswordHash: "stored hash", Picture: "a.png"}
	if created.GetUserId() != ada.ID().String() || !reflect.DeepEqual(used.args[0], imported) {
		t.Fatalf("got %v from %v", created, used.args)
	}
	_, err = s.GetAppUser(ctx, &userv1.GetAppUserRequest{AppId: appID, UserId: userID})
	expect(t, used, "Get", err)
	_, err = s.UpdateAppUser(ctx, &userv1.UpdateAppUserRequest{AppId: appID, UserId: userID, DisplayName: new("A")})
	expect(t, used, "Update", err)
	if !reflect.DeepEqual(used.args, []any{shop.ID(), ada.ID(), accounts.ProfileChange{DisplayName: new("A")}}) {
		t.Fatalf("args %v", used.args)
	}
	_, err = s.DisableUser(ctx, &userv1.DisableUserRequest{AppId: appID, UserId: userID})
	expect(t, used, "Disable", err)
	_, err = s.EnableUser(ctx, &userv1.EnableUserRequest{AppId: appID, UserId: userID})
	expect(t, used, "Enable", err)
	_, err = s.DeleteUser(ctx, &userv1.DeleteUserRequest{AppId: appID, UserId: userID})
	expect(t, used, "DeleteUser", err)

	used.err = errors.New("database down")
	for name, call := range map[string]func(app, user string) error{
		"ListUsers":  func(a, _ string) error { _, err := s.ListUsers(ctx, &userv1.ListUsersRequest{AppId: a}); return err },
		"CreateUser": func(a, _ string) error { _, err := s.CreateUser(ctx, &userv1.CreateUserRequest{AppId: a}); return err },
		"GetAppUser": func(a, u string) error {
			_, err := s.GetAppUser(ctx, &userv1.GetAppUserRequest{AppId: a, UserId: u})
			return err
		},
		"DeleteUser": func(a, u string) error {
			_, err := s.DeleteUser(ctx, &userv1.DeleteUserRequest{AppId: a, UserId: u})
			return err
		},
	} {
		if err := call(appID, userID); !errors.Is(err, used.err) {
			t.Errorf("%s: got %v", name, err)
		}
		if err := call("nope", userID); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of a malformed app: got %v", name, err)
		}
		if name != "ListUsers" && name != "CreateUser" {
			if err := call(appID, "nope"); !errors.Is(err, user.ErrNotFound) {
				t.Errorf("%s of a malformed user: got %v", name, err)
			}
		}
	}
}

// appsSpy implements the app management that TestAppServerParsesIDs and the
// end-to-end tests do not reach.
type appsSpy struct {
	Apps
	*spy
}

// noIcon is where the apps' icons are when none has one.
func noIcon(*app.App) string { return "" }

// hook is the webhook appsSpy answers with, rotated once.
var hook = func() *app.Webhook {
	w, _ := app.NewWebhook(uuid.NewV7(), shop.ID(), app.WebhookSpec{URL: "https://shop.example.test/hooks", EventTypes: []string{"user.*"}}, true, time.Now())
	w.RotateSecret(time.Now())
	return w
}()

func (r appsSpy) CreateWebhook(_ context.Context, appID uuid.UUID, spec app.WebhookSpec, enabled bool) (*app.Webhook, error) {
	return hook, r.record("CreateWebhook", appID, spec, enabled)
}

func (r appsSpy) ListWebhooks(_ context.Context, appID uuid.UUID) ([]*app.Webhook, error) {
	return []*app.Webhook{hook}, r.record("ListWebhooks", appID)
}

func (r appsSpy) GetWebhook(_ context.Context, appID, id uuid.UUID) (*app.Webhook, error) {
	return hook, r.record("GetWebhook", appID, id)
}

func (r appsSpy) UpdateWebhook(_ context.Context, appID, id uuid.UUID, change apps.WebhookChange) (*app.Webhook, error) {
	return hook, r.record("UpdateWebhook", appID, id, change)
}

func (r appsSpy) RotateWebhookSecret(_ context.Context, appID, id uuid.UUID) (*app.Webhook, string, error) {
	return hook, "whsec_new", r.record("RotateWebhookSecret", appID, id)
}

func (r appsSpy) DeleteWebhook(_ context.Context, appID, id uuid.UUID) error {
	return r.record("DeleteWebhook", appID, id)
}

func (r appsSpy) SetPictureURL(_ context.Context, id uuid.UUID, url string) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, time.Now())
	_ = a.SetPictureURL(url)
	return a, r.record("SetPictureURL", id, url)
}

func (r appsSpy) Rename(_ context.Context, id uuid.UUID, name string) (*app.App, error) {
	return shop, r.record("Rename", id, name)
}

func (r appsSpy) Delete(_ context.Context, id uuid.UUID, confirm string) error {
	return r.record("DeleteApp", id, confirm)
}

func (r appsSpy) SetEmailLinks(_ context.Context, id uuid.UUID, links apps.EmailLinks) (*app.App, error) {
	return shop, r.record("SetEmailLinks", id, links)
}

func (r appsSpy) SetLoginPolicy(_ context.Context, id uuid.UUID, p session.LoginPolicy) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, time.Now())
	if err := a.SetLoginPolicy(p); err != nil {
		return nil, err
	}
	return a, r.record("SetLoginPolicy", id, p)
}

func TestAppServerSetsLoginPolicy(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	set, err := s.SetLoginPolicy(t.Context(), &appv1.SetLoginPolicyRequest{AppId: shop.ID().String(), MaxSessions: 5,
		PlatformRules: []*appv1.PlatformRule{{Platform: "windows", Conflict: "reject"}, {Platform: "ios", Conflict: "replace"}}})
	expect(t, used, "SetLoginPolicy", err)
	got := set.GetLoginPolicy()
	if got.GetMaxSessions() != 5 || len(got.GetPlatformRules()) != 2 || got.GetPlatformRules()[0].GetPlatform() != "ios" ||
		got.GetPlatformRules()[0].GetConflict() != "replace" || got.GetPlatformRules()[1].GetConflict() != "reject" {
		t.Fatalf("got %v", set)
	}
	if _, err := s.SetLoginPolicy(t.Context(), &appv1.SetLoginPolicyRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("a malformed app: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetLoginPolicy(t.Context(), &appv1.SetLoginPolicyRequest{AppId: shop.ID().String()}); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
	if !errors.Is(toPublic(session.ErrSignInRejected), errSignedIn) {
		t.Fatal("a rejected sign-in is not reported as such")
	}
}

func (r appsSpy) SetIcon(_ context.Context, id uuid.UUID, image []byte, by uuid.UUID) (*app.App, error) {
	return shop, r.record("SetIcon", id, string(image), by)
}

func (r appsSpy) RemoveIcon(_ context.Context, id, by uuid.UUID) (*app.App, error) {
	return shop, r.record("RemoveIcon", id, by)
}

func (r appsSpy) History(_ context.Context, id, before uuid.UUID, size int) ([]*app.Event, uuid.UUID, error) {
	return []*app.Event{
		{Kind: app.IconRemoved, UserID: before, At: time.Unix(9, 0), Client: activity.Client{IP: "203.0.113.7", UserAgent: "test"}},
		{Kind: app.IconSet, At: time.Unix(8, 0)},
	}, before, r.record("History", id, before, size)
}

func TestAppServerIcons(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, func(a *app.App) string { return "https://auth.test/" + a.ID().String() }, testDefaults)
	id, by := shop.ID().String(), uuid.NewV7()
	ctx := context.WithValue(t.Context(), callerKey{}, caller{kind: signedIn, admin: true, UserID: by})

	set, err := s.SetAppIcon(ctx, &appv1.SetAppIconRequest{AppId: id, Image: []byte("image")})
	expect(t, used, "SetIcon", err)
	if used.args[1] != "image" || used.args[2] != by || set.GetIconUrl() != "https://auth.test/"+id {
		t.Fatalf("set %v from %v", set, used.args)
	}
	_, err = s.RemoveAppIcon(ctx, &appv1.RemoveAppIconRequest{AppId: id})
	expect(t, used, "RemoveIcon", err)
	if used.args[1] != by {
		t.Fatalf("removed by %v", used.args[1])
	}
	listed, err := s.ListAppEvents(ctx, &appv1.ListAppEventsRequest{AppId: id, PageSize: 2, PageToken: by.String()})
	expect(t, used, "History", err)
	if events := listed.GetEvents(); len(events) != 2 || listed.GetNextPageToken() != by.String() || used.args[2] != 2 ||
		events[0].GetType() != "icon_removed" || events[0].GetUserId() != by.String() || events[0].GetIpAddress() != "203.0.113.7" ||
		events[0].GetUserAgent() != "test" || events[0].GetTime().GetSeconds() != 9 || events[1].GetType() != "icon_set" || events[1].GetUserId() != "" {
		t.Fatalf("listed %v", listed)
	}
	if _, err := s.ListAppEvents(ctx, &appv1.ListAppEventsRequest{AppId: id, PageToken: "nope"}); err == nil {
		t.Fatal("a malformed page token was taken")
	}

	used.err = errors.New("database down")
	for name, call := range map[string]func(id string) error{
		"set": func(id string) error { _, err := s.SetAppIcon(ctx, &appv1.SetAppIconRequest{AppId: id}); return err },
		"remove": func(id string) error {
			_, err := s.RemoveAppIcon(ctx, &appv1.RemoveAppIconRequest{AppId: id})
			return err
		},
		"list": func(id string) error {
			_, err := s.ListAppEvents(ctx, &appv1.ListAppEventsRequest{AppId: id})
			return err
		},
	} {
		if err := call("nope"); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of a malformed app: %v", name, err)
		}
		if err := call(id); !errors.Is(err, used.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAppServerWebhooks(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	ctx, appID, hookID := t.Context(), shop.ID().String(), hook.ID().String()

	created, err := s.CreateWebhook(ctx, &appv1.CreateWebhookRequest{AppId: appID, Url: "https://x.test/hooks", EventTypes: []string{"user.*"}, Description: "d", Enabled: true})
	expect(t, used, "CreateWebhook", err)
	spec := used.args[1].(app.WebhookSpec)
	if created.GetSecret() != hook.Secret() || created.GetWebhook().GetWebhookId() != hookID || spec.URL != "https://x.test/hooks" ||
		spec.Description != "d" || used.args[2] != true || !created.GetWebhook().GetEnabled() || created.GetWebhook().GetPreviousSecretExpireTime() == nil || created.GetWebhook().GetEventTypes()[0] != "user.*" {
		t.Fatalf("got %v from %v", created, used.args)
	}
	listed, err := s.ListWebhooks(ctx, &appv1.ListWebhooksRequest{AppId: appID})
	expect(t, used, "ListWebhooks", err)
	if len(listed.GetWebhooks()) != 1 || listed.GetWebhooks()[0].GetUrl() != hook.URL() {
		t.Fatalf("listed %v", listed)
	}
	_, err = s.GetWebhook(ctx, &appv1.GetWebhookRequest{AppId: appID, WebhookId: hookID})
	expect(t, used, "GetWebhook", err)

	url, off := "http://chat/hooks", false
	_, err = s.UpdateWebhook(ctx, &appv1.UpdateWebhookRequest{AppId: appID, WebhookId: hookID, Url: &url, Enabled: &off,
		EventTypes: &appv1.EventTypes{}})
	expect(t, used, "UpdateWebhook", err)
	change := used.args[2].(apps.WebhookChange)
	if *change.URL != url || change.Enabled == nil || *change.Enabled || change.EventTypes == nil || len(*change.EventTypes) != 0 || change.Description != nil {
		t.Fatalf("change: %+v", change)
	}
	_, err = s.UpdateWebhook(ctx, &appv1.UpdateWebhookRequest{AppId: appID, WebhookId: hookID})
	expect(t, used, "UpdateWebhook", err)
	if change := used.args[2].(apps.WebhookChange); change.EventTypes != nil || change.URL != nil {
		t.Fatalf("an empty update changed %+v", change)
	}
	rotated, err := s.RotateWebhookSecret(ctx, &appv1.RotateWebhookSecretRequest{AppId: appID, WebhookId: hookID})
	expect(t, used, "RotateWebhookSecret", err)
	if rotated.GetSecret() != "whsec_new" {
		t.Fatalf("rotated %v", rotated)
	}
	_, err = s.DeleteWebhook(ctx, &appv1.DeleteWebhookRequest{AppId: appID, WebhookId: hookID})
	expect(t, used, "DeleteWebhook", err)

	used.err = errors.New("database down")
	for name, call := range map[string]func(a, w string) error{
		"Create": func(a, _ string) error {
			_, err := s.CreateWebhook(ctx, &appv1.CreateWebhookRequest{AppId: a})
			return err
		},
		"List": func(a, _ string) error {
			_, err := s.ListWebhooks(ctx, &appv1.ListWebhooksRequest{AppId: a})
			return err
		},
		"Get": func(a, w string) error {
			_, err := s.GetWebhook(ctx, &appv1.GetWebhookRequest{AppId: a, WebhookId: w})
			return err
		},
		"Update": func(a, w string) error {
			_, err := s.UpdateWebhook(ctx, &appv1.UpdateWebhookRequest{AppId: a, WebhookId: w})
			return err
		},
		"Rotate": func(a, w string) error {
			_, err := s.RotateWebhookSecret(ctx, &appv1.RotateWebhookSecretRequest{AppId: a, WebhookId: w})
			return err
		},
		"Delete": func(a, w string) error {
			_, err := s.DeleteWebhook(ctx, &appv1.DeleteWebhookRequest{AppId: a, WebhookId: w})
			return err
		},
	} {
		if err := call(appID, hookID); !errors.Is(err, used.err) {
			t.Errorf("%s: got %v", name, err)
		}
		if err := call("nope", hookID); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of a malformed app: got %v", name, err)
		}
		if name != "Create" && name != "List" {
			if err := call(appID, "nope"); !errors.Is(err, app.ErrWebhookNotFound) {
				t.Errorf("%s of a malformed webhook: got %v", name, err)
			}
		}
	}
	if !errors.Is(toPublic(app.ErrWebhookNotFound), errNoWebhook) || !errors.Is(toPublic(app.ErrTooManyWebhooks), errTooManyHooks) {
		t.Fatal("webhook errors are not translated")
	}
}

func TestAppServerRenamesAndDeletes(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	ctx, id := t.Context(), shop.ID().String()

	_, err := s.RenameApp(ctx, &appv1.RenameAppRequest{AppId: id, Name: "Store"})
	expect(t, used, "Rename", err)
	const pictures = "https://cdn.example.test/{key}"
	set, err := s.SetPictureURL(ctx, &appv1.SetPictureURLRequest{AppId: id, PictureUrl: pictures})
	expect(t, used, "SetPictureURL", err)
	if set.GetPictureUrl() != pictures || used.args[1] != pictures {
		t.Fatalf("got %v from %v", set, used.args)
	}
	_, err = s.DeleteApp(ctx, &appv1.DeleteAppRequest{AppId: id, ConfirmName: "Shop"})
	expect(t, used, "DeleteApp", err)
	_, err = s.SetEmailLinks(ctx, &appv1.SetEmailLinksRequest{AppId: id, ChangeEmailUrl: "https://x.example/c"})
	expect(t, used, "SetEmailLinks", err)
	if used.args[1] != (apps.EmailLinks{ChangeEmail: "https://x.example/c"}) {
		t.Fatalf("args %v", used.args)
	}
	used.err = errors.New("database down")
	for _, call := range []func(id string) error{
		func(id string) error { _, err := s.RenameApp(ctx, &appv1.RenameAppRequest{AppId: id}); return err },
		func(id string) error { _, err := s.DeleteApp(ctx, &appv1.DeleteAppRequest{AppId: id}); return err },
	} {
		if err := call(id); !errors.Is(err, used.err) {
			t.Errorf("got %v", err)
		}
		if err := call("nope"); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("a malformed app: %v", err)
		}
	}
}

// A signed-in user's calls on their own account count against them, wherever
// they come from.
func TestClientLimitKeysUsersOnTheirAccount(t *testing.T) {
	ctx, err := testAuth("").identify(t.Context(), "Bearer "+userToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	key := "user/" + signedInAs.UserID.String()
	limit := ClientLimit(limiter{key: true}, nil)
	for method, allowed := range map[string]bool{profileMethod: true, registerMethod: true} {
		withIP := context.WithValue(ctx, clientIPKey{}, netip.MustParseAddr("203.0.113.7"))
		_, err := limit.Unary(withIP, nil, &grpc.UnaryServerInfo{FullMethod: method}, pass)
		if (err == nil) != allowed {
			t.Errorf("%s: got %v", method, err)
		}
	}
}

func TestListingEvents(t *testing.T) {
	used := &spy{}
	next, before := uuid.NewV7(), uuid.NewV7()
	own := ownAccount{spy: used, next: next}
	account := NewAccountServer(own, own)
	got, err := serve(t, bearer(userToken), accountv1.AccountService_ListEvents_FullMethodName, account.ListEvents,
		&accountv1.ListEventsRequest{PageSize: 5, PageToken: before.String()})
	expect(t, used, "History", err)
	e := got.GetEvents()[0]
	if got.GetNextPageToken() != next.String() || e.GetType() != "signed_in" || e.GetIpAddress() != "203.0.113.7" ||
		e.GetUserAgent() != "browser" || e.GetTime().GetSeconds() != 1 || !slices.Equal(used.args, []any{signedInAs, before, 5}) {
		t.Fatalf("got %v from %v", got, used.args)
	}
	admin := NewUserAdminServer(operatorUsers{spy: used}, nil)
	ids := &userv1.ListUserEventsRequest{AppId: shop.ID().String(), UserId: ada.ID().String()}
	listed, err := admin.ListUserEvents(t.Context(), ids)
	expect(t, used, "History", err)
	if len(listed.GetEvents()) != 1 || listed.GetNextPageToken() != "" {
		t.Fatalf("got %v", listed)
	}

	garbled := &accountv1.ListEventsRequest{PageToken: "nope"}
	if _, err := serve(t, bearer(userToken), accountv1.AccountService_ListEvents_FullMethodName, account.ListEvents, garbled); code(err) != codes.InvalidArgument {
		t.Fatalf("got %v", err)
	}
	ids.PageToken = "nope"
	if _, err := admin.ListUserEvents(t.Context(), ids); err == nil {
		t.Fatal("a garbled page token was accepted")
	}
	ids.PageToken = ""
	if _, err := admin.ListUserEvents(t.Context(), &userv1.ListUserEventsRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := account.ListEvents(t.Context(), nil); !errors.Is(err, errCredentials) {
		t.Fatalf("anonymously: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := admin.ListUserEvents(t.Context(), ids); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
	ctx, _ := testAuth("").identify(t.Context(), "Bearer "+userToken, nil)
	if _, err := account.ListEvents(ctx, nil); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

// The client of a request is the one a backend reports, or else the sender.
func TestIdentifiedClient(t *testing.T) {
	for name, tc := range map[string]struct {
		md   metadata.MD
		want string
	}{
		"over HTTP":      {metadata.Pairs(UserAgentHeader, "browser", "user-agent", "grpc-go"), "browser"},
		"over gRPC":      {metadata.Pairs("user-agent", "grpc-go"), "grpc-go"},
		"backend":        {metadata.Pairs("authorization", "Bearer sk_backend", ClientUserAgentHeader, "phone", "user-agent", "grpc-go"), "phone"},
		"silent backend": {metadata.Pairs("authorization", "Bearer sk_backend", "user-agent", "grpc-go"), ""},
		"nothing":        {metadata.MD{}, ""},
	} {
		ctx, err := testAuth("").identify(metadata.NewIncomingContext(t.Context(), tc.md), strings.Join(tc.md.Get("authorization"), ""), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := activity.ClientFrom(ctx).UserAgent; got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func (r appsSpy) MailTemplates(_ context.Context, appID uuid.UUID) ([]apps.MailTemplate, error) {
	return []apps.MailTemplate{customTemplate}, r.record("MailTemplates", appID)
}

func (r appsSpy) SetMailTemplate(_ context.Context, appID uuid.UUID, t app.MailTemplate) (apps.MailTemplate, error) {
	return customTemplate, r.record("SetMailTemplate", appID, t)
}

func (r appsSpy) ResetMailTemplate(_ context.Context, appID uuid.UUID, name string) (apps.MailTemplate, error) {
	return customTemplate, r.record("ResetMailTemplate", appID, name)
}

var customTemplate = apps.MailTemplate{Name: "verify_email", Subject: "s", Text: "t", Custom: true}

func TestAppServerMailTemplates(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	ctx, id := t.Context(), shop.ID().String()

	listed, err := s.ListMailTemplates(ctx, &appv1.ListMailTemplatesRequest{AppId: id})
	expect(t, used, "MailTemplates", err)
	got := listed.GetTemplates()[0]
	if got.GetName() != "verify_email" || got.GetSubject() != "s" || got.GetText() != "t" || !got.GetCustom() {
		t.Fatalf("got %v", got)
	}
	_, err = s.SetMailTemplate(ctx, &appv1.SetMailTemplateRequest{AppId: id, Name: "n", Subject: "s", Text: "t"})
	expect(t, used, "SetMailTemplate", err)
	if used.args[1] != (app.MailTemplate{Name: "n", Subject: "s", Text: "t"}) {
		t.Fatalf("args %v", used.args)
	}
	_, err = s.ResetMailTemplate(ctx, &appv1.ResetMailTemplateRequest{AppId: id, Name: "n"})
	expect(t, used, "ResetMailTemplate", err)

	used.err = errors.New("database down")
	for name, call := range map[string]func(id string) error{
		"list": func(id string) error {
			_, err := s.ListMailTemplates(ctx, &appv1.ListMailTemplatesRequest{AppId: id})
			return err
		},
		"set": func(id string) error {
			_, err := s.SetMailTemplate(ctx, &appv1.SetMailTemplateRequest{AppId: id})
			return err
		},
		"reset": func(id string) error {
			_, err := s.ResetMailTemplate(ctx, &appv1.ResetMailTemplateRequest{AppId: id})
			return err
		},
	} {
		if err := call(id); !errors.Is(err, used.err) {
			t.Errorf("%s: got %v", name, err)
		}
		if err := call("nope"); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of a malformed app: %v", name, err)
		}
	}
	if !errors.Is(toPublic(app.ErrUnknownMailTemplate), errNoTemplate) {
		t.Fatal("an unknown template is not reported as not found")
	}
}
