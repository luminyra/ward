package admin

import (
	"context"
	"time"

	"github.com/luminyra/cask"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type ServiceAccounts struct {
	wardv1.UnimplementedServiceAccountServiceServer
	*dependencies
}

func (s *ServiceAccounts) RotateSecret(ctx context.Context, req *wardv1.RotateSecretRequest) (*wardv1.RotateSecretResponse, error) {
	tenantID, id := validatedID(req.GetTenantId()), validatedID(req.GetId())
	clientSecret := secret.NewClientSecret()
	hash := secret.Digest(clientSecret)
	now := s.now()
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.store.DB.Get[bool](ctx, `
			UPDATE service_accounts
			SET previous_secret_hash = secret_hash, previous_expires_at = @expires,
			    secret_hash = @hash, updated_at = @now, version = version + 1
			WHERE tenant_id = @tenant AND id = @id
			RETURNING TRUE
		`, cask.Args{"tenant": tenantID, "id": id, "hash": hash[:], "now": now, "expires": now.Add(24 * time.Hour)}); err != nil {
			return err
		}
		return s.event(ctx, tenantID, id, "service_account.secret_rotated", "service_account")
	})
	if err != nil {
		return nil, publicError(err)
	}
	_ = grpc.SetHeader(ctx, metadata.Pairs("cache-control", "no-store"))
	return &wardv1.RotateSecretResponse{ClientSecret: clientSecret}, nil
}
