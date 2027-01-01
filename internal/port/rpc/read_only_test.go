package rpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/ward/internal/domain/app"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// What a key that only reads may do with each method of ward, public ones
// included. A new method fails TestReadOnlyKeys until it is here: say no unless
// it looks up users, roles or organizations, changes nothing, and tells no
// secret, key or session.
const (
	reads = true
	no    = false
)

var forReaders = map[string]map[string]bool{
	"ward.access.v1.AccessService": {
		"CreateOrganization": no, "ListOrganizations": reads, "GetOrganization": reads, "RenameOrganization": no,
		"DeleteOrganization": no, "ListMembers": reads, "SetMember": no, "RemoveMember": no, "SetRoles": no,
		"GetAccess": reads, "ListUsersWithRoles": reads, "GetCallingKey": reads, "ListMyOrganizations": no,
	},
	"ward.user.v1.UserService": {
		"Register": no, "GetAccountRules": no, "VerifyEmail": no, "ResendVerificationEmail": no, "RequestPasswordReset": no, "ResetPassword": no,
		"ConfirmEmailChange": no, "GetUser": reads, "UpdateUser": no, "ListUserIdentities": reads, "ListPushTargets": reads,
		"UnregisterPushToken": no, "ReportUser": no,
	},
	"ward.machine.v1.MachineService": {
		"CreateMachine": no, "ListMachines": no, "GetMachine": reads, "UpdateMachine": no, "DisableMachine": no, "EnableMachine": no,
		"DeleteMachine": no, "AddMachineKey": no, "DeleteMachineKey": no, "CreateEnrollmentCode": no, "ListMachineEvents": no,
		"EnrollMachine": no, "ListMyMachines": no, "DisableMyMachine": no, "DeleteMyMachine": no, "DeleteMyMachineKey": no,
	},
	"ward.account.v1.AccountService": {
		"GetProfile": no, "UpdateProfile": no, "SetUsername": no, "ChangePhone": no, "ConfirmPhoneChange": no, "ChangePassword": no, "ChangeEmail": no, "ConfirmOwnEmailChange": no, "DeleteAccount": no, "GetFactors": no, "EnrollTotp": no, "ConfirmTotp": no, "DisableTotp": no, "RegenerateRecoveryCodes": no, "ListPasskeys": no, "BeginPasskeyRegistration": no, "CreatePasskey": no, "DeletePasskey": no, "ListIdentities": no, "DeleteIdentity": no, "ListSessions": no, "RevokeSession": no, "ListEvents": no, "SetPushToken": no, "RevokeAllSessions": no, "ClaimDeviceLogin": no, "ApproveDeviceLogin": no, "RefuseDeviceLogin": no,
	},
	"ward.app.v1.AppService": {
		"CreateApp": no, "ListApps": no, "GetApp": no, "SetAllowedOrigins": no, "SetEmailLinks": no, "SetLoginPolicy": no, "SetSignUp": no, "SetPasskeys": no, "SetRedirectURIs": no, "SetSignIn": no, "SetUsernamePolicy": no, "SetPasswordPolicy": no, "SetAccountRates": no, "SetSessionPolicy": no, "SetCodePolicy": no, "SetDeviceLoginLifetime": no, "SetTextRate": no, "SetDeviceLogin": no, "SetIdentityProvider": no, "RemoveIdentityProvider": no, "SetPictureURL": no, "RenameApp": no, "SetAppIcon": no, "RemoveAppIcon": no, "ListAppEvents": no, "DeleteApp": no, "ListMailTemplates": no, "SetMailTemplate": no, "ResetMailTemplate": no, "CreateSecretKey": no, "ListSecretKeys": no, "RevokeSecretKey": no, "CreateWebhook": no, "ListWebhooks": no, "GetWebhook": no, "UpdateWebhook": no, "RotateWebhookSecret": no, "DeleteWebhook": no,
	},
	"ward.session.v1.SessionService": {
		"Login": no, "SendCode": no, "SignInWithCode": no, "VerifyFactor": no, "BeginPasskey": no, "SignInWithPasskey": no, "BeginDeviceLogin": no, "GetDeviceLogin": no, "SignInWithDevice": no, "CancelDeviceLogin": no, "Refresh": no, "Logout": no,
	},
	"ward.user.v1.UserAdminService": {
		"CreateUser": no, "ListUsers": no, "GetAppUser": no, "UpdateAppUser": no, "DisableUser": no, "EnableUser": no, "DeleteUser": no, "SetPassword": no, "ResetFactors": no, "ImportIdentity": no, "ListAppUserIdentities": no, "ListUserEvents": no,
		"ListReportCases": no, "GetReportCase": no, "ListCaseReports": no, "SettleReportCase": no,
	},
}

// TestReadOnlyKeys walks every method of every service through the middleware
// that ward serves it with.
func TestReadOnlyKeys(t *testing.T) {
	a := testAuth(testAdminToken)
	seen := 0
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(f.Package()), "ward.") {
			return true
		}
		for i := range f.Services().Len() {
			s := f.Services().Get(i)
			for j := range s.Methods().Len() {
				m := s.Methods().Get(j)
				seen++
				method := "/" + string(s.FullName()) + "/" + string(m.Name())
				may, known := forReaders[string(s.FullName())][string(m.Name())]
				if !known {
					t.Errorf("%s: say in forReaders whether a key that only reads may call it", method)
					continue
				}
				id, err := call(t, a, method, bearer("rk_reader"))
				switch {
				case may && (err != nil || id != backendApp.ID()):
					t.Errorf("%s: refused: %v", method, err)
				case !may && (code(err) != codes.PermissionDenied || !errors.Is(err, errReadOnlyKey)):
					t.Errorf("%s: got %v, want READ_ONLY_KEY", method, err)
				}
			}
		}
		return true
	})
	listed, allowed := 0, 0
	for _, methods := range forReaders {
		listed += len(methods)
		for _, may := range methods {
			if may {
				allowed++
			}
		}
	}
	if seen < 60 || seen != listed || allowed != len(readOnlyMethods) {
		t.Errorf("%d methods served, %d listed; %d of them for readers, %d admitted", seen, listed, allowed, len(readOnlyMethods))
	}
	if _, err := call(t, a, "/ward.app.v1.AppService/Nope", bearer("rk_reader")); !errors.Is(err, errReadOnlyKey) {
		t.Errorf("a method nobody knows: %v", err)
	}
}

func TestReadOnlyKeysAreIdentified(t *testing.T) {
	a := testAuth(testAdminToken)
	if id, err := call(t, a, getUserMethod, bearer("rk_cached")); err != nil || id != backendApp.ID() {
		t.Errorf("cached: %v, %v", id, err)
	}
	// A key of one sort is none of the other, whatever it begins with.
	for _, key := range []string{"rk_backend", "rk_", "sk_reader", "sk_cached_reader"} {
		if _, err := call(t, a, getUserMethod, bearer(key)); code(err) != codes.Unauthenticated {
			t.Errorf("%s: %v", key, err)
		}
	}
	// It names no other app to act for, and speaks for no end user.
	md := metadata.Join(bearer("rk_reader"), metadata.Pairs(ForAppHeader, shop.ID().String(), AppHeader, shop.ID().String(), ClientIPHeader, "203.0.113.7"))
	_, err := chain(t.Context(), a, nil, getUserMethod, md, nil, func(ctx context.Context, _ any) (any, error) {
		if id, err := CallerApp(ctx); err != nil || id != backendApp.ID() || ClientIP(ctx).IsValid() || !onlyReads(ctx) {
			t.Errorf("%v at %v: %v", id, ClientIP(ctx), err)
		}
		if _, err := signedInUser(ctx); err == nil {
			t.Error("is a signed-in user")
		}
		return nil, nil
	})
	if err != nil {
		t.Error(rpc.Public(err))
	}
	if IsAccessToken("Bearer " + app.GenerateReadOnlyKey()) {
		t.Error("a key passes for an access token")
	}
}
