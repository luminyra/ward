package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type validationMe struct {
	wardv1.UnimplementedMeServiceServer
}

type fixtureAuth struct {
	wardv1.UnimplementedAuthServiceServer
}

const (
	accessFixture   = "synthetic-access-credential-from-login"
	refreshFixture  = "synthetic-refresh-credential-from-login"
	passwordFixture = "synthetic-password-supplied-in-request"
)

func (fixtureAuth) Login(ctx context.Context, _ *wardv1.LoginRequest) (*wardv1.Tokens, error) {
	_ = grpc.SetHeader(ctx, metadata.Pairs("cache-control", "no-store"))
	return &wardv1.Tokens{AccessToken: accessFixture, RefreshToken: refreshFixture}, nil
}

func TestNativeAndRESTValidation(t *testing.T) {
	var logs bytes.Buffer
	logger := newLogger(&logs)
	endpoint := rpc.NewEndpoint("127.0.0.1:0", rpc.Options{})
	defer endpoint.Close()
	gateway := rest.Mount(endpoint, rest.Options{})
	if err := wardv1.RegisterMeServiceTrans(gateway, validationMe{}); err != nil {
		t.Fatal("cannot register the fixture Me service")
	}
	if err := wardv1.RegisterAuthServiceTrans(gateway, fixtureAuth{}); err != nil {
		t.Fatal("cannot register the fixture Auth service")
	}
	if err := endpoint.Start(t.Context()); err != nil {
		t.Fatal("cannot start the fixture gRPC endpoint")
	}
	client, err := grpc.NewClient(endpoint.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal("cannot create the fixture gRPC client")
	}
	defer client.Close()
	me := wardv1.NewMeServiceClient(client)
	_, err = me.ListMySessions(t.Context(), &wardv1.ListMySessionsRequest{OrderBy: accessFixture})
	rpcStatus := status.Convert(err)
	if rpcStatus.Code() != codes.InvalidArgument || len(rpcStatus.Details()) != 1 {
		t.Fatal("gRPC did not return the invalid-sort field detail")
	}
	detail, ok := rpcStatus.Details()[0].(*errdetails.BadRequest)
	if !ok || len(detail.GetFieldViolations()) != 1 {
		t.Fatal("gRPC did not return a BadRequest detail")
	}
	field := detail.GetFieldViolations()[0]
	if field.GetField() != "order_by" || field.GetReason() != "INVALID_SORT" {
		t.Fatal("gRPC validation dropped the field or reason")
	}

	httpHandler := accessLog(logger, gateway)
	out := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/me/sessions?order_by="+url.QueryEscape(accessFixture), nil)
	req.Header.Set("Authorization", "Bearer "+accessFixture)
	httpHandler.ServeHTTP(out, req)
	var problem struct {
		Details []struct {
			Type   string `json:"@type"`
			Fields []struct {
				Field  string `json:"field"`
				Reason string `json:"reason"`
			} `json:"fieldViolations"`
		} `json:"details"`
	}
	if out.Code != http.StatusBadRequest || json.Unmarshal(out.Body.Bytes(), &problem) != nil ||
		len(problem.Details) != 1 || problem.Details[0].Type != "type.googleapis.com/google.rpc.BadRequest" ||
		len(problem.Details[0].Fields) != 1 || problem.Details[0].Fields[0].Field != "order_by" ||
		problem.Details[0].Fields[0].Reason != "INVALID_SORT" {
		t.Fatal("REST validation differs from native gRPC")
	}
	if bytes.Contains(out.Body.Bytes(), []byte(accessFixture)) || strings.Contains(err.Error(), accessFixture) {
		t.Fatal("sort validation returned the private fixture value")
	}

	var headers metadata.MD
	auth := wardv1.NewAuthServiceClient(client)
	_, err = auth.Login(t.Context(), &wardv1.LoginRequest{
		Tenant: "example", Email: "fixture@example.test", Password: passwordFixture,
	}, grpc.Header(&headers))
	if err != nil || !strings.Contains(strings.Join(headers.Get("cache-control"), ","), "no-store") {
		t.Fatal("gRPC authentication did not propagate its no-store header")
	}
	out = httptest.NewRecorder()
	body := `{"tenant":"example","email":"fixture@example.test","password":"` + passwordFixture + `"}`
	req = httptest.NewRequest(http.MethodPost, "/v1/auth:login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	httpHandler.ServeHTTP(out, req)
	if out.Code != http.StatusOK || !bytes.Contains(out.Body.Bytes(), []byte(accessFixture)) {
		t.Fatal("fixture REST login did not complete")
	}
	for _, credential := range []string{passwordFixture, accessFixture, refreshFixture} {
		if bytes.Contains(logs.Bytes(), []byte(credential)) {
			t.Fatal("a transport fixture credential appeared in the logs")
		}
	}
}
