package wardv1

import (
	"slices"
	"testing"

	"github.com/luminyra/cask"
	transv1 "github.com/luminyra/trans/proto/trans/v1"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type serviceContract struct {
	file    protoreflect.FileDescriptor
	methods map[string]string
}

func serviceContracts() []serviceContract {
	return []serviceContract{
		{File_ward_v1_auth_proto, map[string]string{"Login": "public", "Refresh": "public", "Logout": "public"}},
		{File_ward_v1_me_proto, map[string]string{"GetMe": "", "ChangePassword": "", "ListMySessions": "ward.me", "RevokeMySession": "ward.me"}},
		{File_ward_v1_tenant_proto, map[string]string{
			"CreateTenant": "ward.tenants.write", "GetTenant": "ward.tenants.read", "ListTenants": "ward.tenants.read",
			"UpdateTenant": "ward.tenants.write", "SuspendTenant": "ward.tenants.write", "ResumeTenant": "ward.tenants.write",
		}},
		{File_ward_v1_user_proto, map[string]string{
			"CreateUser": "ward.users.write", "GetUser": "ward.users.read", "ListUsers": "ward.users.read", "UpdateUser": "ward.users.write",
			"DisableUser": "ward.users.write", "EnableUser": "ward.users.write", "DeleteUser": "ward.users.write", "ResetPassword": "ward.users.write",
		}},
		{File_ward_v1_role_proto, map[string]string{
			"CreateRole": "ward.roles.write", "GetRole": "ward.roles.read", "ListRoles": "ward.roles.read", "UpdateRole": "ward.roles.write",
			"DeleteRole": "ward.roles.write", "AssignRole": "ward.roles.write", "UnassignRole": "ward.roles.write",
		}},
		{File_ward_v1_service_account_proto, map[string]string{
			"CreateServiceAccount": "ward.service_accounts.write", "GetServiceAccount": "ward.service_accounts.read", "ListServiceAccounts": "ward.service_accounts.read",
			"UpdateServiceAccount": "ward.service_accounts.write", "RotateSecret": "ward.service_accounts.write", "DisableServiceAccount": "ward.service_accounts.write",
			"DeleteServiceAccount": "ward.service_accounts.write",
		}},
		{File_ward_v1_session_proto, map[string]string{"ListSessions": "ward.users.read", "RevokeSession": "ward.users.write", "RevokeUserSessions": "ward.users.write"}},
		{File_ward_v1_audit_proto, map[string]string{"ListAuditEvents": "ward.audit.read"}},
	}
}

func TestServiceContract(t *testing.T) {
	for _, service := range serviceContracts() {
		methods := service.file.Services().Get(0).Methods()
		if methods.Len() != len(service.methods) {
			t.Fatalf("%s has %d RPCs, want %d", service.file.Path(), methods.Len(), len(service.methods))
		}
		for name, access := range service.methods {
			t.Run(name, func(t *testing.T) {
				method := methods.ByName(protoreflect.Name(name))
				if method == nil {
					t.Fatal("RPC missing from the descriptor")
				}
				options := method.Options().(*descriptorpb.MethodOptions)
				if !proto.HasExtension(options, transv1.E_Access) || !proto.HasExtension(options, annotations.E_Http) {
					t.Fatal("RPC requires HTTP and access declarations")
				}
				gotAccess := proto.GetExtension(options, transv1.E_Access).(*transv1.Access)
				var wantScopes []string
				if access != "" && access != "public" {
					wantScopes = []string{access}
				}
				if gotAccess.GetPublic() != (access == "public") || !slices.Equal(gotAccess.GetScopes(), wantScopes) {
					t.Fatal("RPC access differs from the Ward design")
				}
				testRequestContract(t, method.Input())
			})
		}
	}
}

const fixtureTenantID = "01920000-0000-7000-8000-000000000001"

func validRequest(t *testing.T, input protoreflect.MessageDescriptor) protoreflect.Message {
	t.Helper()
	messageType, err := protoregistry.GlobalTypes.FindMessageByName(input.FullName())
	if err != nil {
		t.Fatal("generated Go request cannot be found")
	}
	request := messageType.New()
	id := fixtureTenantID
	values := map[protoreflect.Name]string{
		"id": id, "tenant_id": id, "user_id": id, "role_id": id, "actor_id": id,
		"email": "example@localhost.dev", "tenant": "example", "slug": "example", "name": "Example",
		"password": "synthetic-passphrase", "current_password": "synthetic-passphrase", "new_password": "synthetic-new-passphrase",
	}
	for name, value := range values {
		if field := input.Fields().ByName(name); field != nil {
			request.Set(field, protoreflect.ValueOfString(value))
		}
	}
	return request
}

func testRequestContract(t *testing.T, input protoreflect.MessageDescriptor) {
	t.Helper()
	request := validRequest(t, input)
	validator, ok := request.Interface().(interface{ Validate() error })
	if !ok {
		t.Fatal("generated request has no validation")
	}
	if err := validator.Validate(); err != nil {
		t.Fatal("valid fixture rejected")
	}
	if field := input.Fields().ByName("order_by"); field != nil {
		request.Set(field, protoreflect.ValueOfString("-created"))
		ordered, ok := request.Interface().(interface{ Order() cask.Ordering })
		if !ok || ordered.Order().Err() != nil {
			t.Fatal("list request rejected the created sort")
		}
		request.Set(field, protoreflect.ValueOfString("unknown"))
		assertViolation(t, validator.Validate(), "order_by", "INVALID_SORT")
	}
}

func TestAuditFilterValidation(t *testing.T) {
	request := &ListAuditEventsRequest{
		TenantId: "01920000-0000-7000-8000-000000000001",
		Since:    &timestamppb.Timestamp{Nanos: -1},
	}
	assertViolation(t, request.Validate(), "since", "INVALID_TIME")
}

func TestUpdatePresence(t *testing.T) {
	const tenantID = "01920000-0000-7000-8000-000000000001"
	const roleID = "01920000-0000-7000-8000-000000000002"
	request := &UpdateRoleRequest{TenantId: tenantID, Id: roleID}
	for _, description := range []*string{nil, proto.String(""), proto.String("Example role")} {
		request.Description = description
		wire, err := proto.Marshal(request)
		if err != nil {
			t.Fatal("role update cannot be serialized")
		}
		var decoded UpdateRoleRequest
		if err := proto.Unmarshal(wire, &decoded); err != nil || !proto.Equal(request, &decoded) {
			t.Fatal("role update lost presence or values in transit")
		}
		if err := decoded.Validate(); err != nil {
			t.Fatal("valid role update rejected")
		}
	}
}
