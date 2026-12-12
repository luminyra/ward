// Package admin implements Ward's tenant-scoped management services.
package admin

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/errs"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/guard"
	"github.com/luminyra/ward/internal/reasons"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

var (
	notFound        = errs.New("ward: resource missing", trans.Status(trans.NotFound), errs.Public.Attr("Not found."))
	emailTaken      = reasons.New(trans.AlreadyExists, reasons.EmailTaken, "Email already in use.", "ward: email conflict")
	lastAdmin       = reasons.New(trans.FailedPrecondition, reasons.LastAdmin, "A tenant must retain an active administrator.", "ward: last active administrator")
	operationFailed = errors.New("ward: administrative operation failed")
)

type dependencies struct {
	store     *store.Store
	passwords *secret.Passwords
	now       func() time.Time
	record    func(context.Context, store.AuditEvent) error
}

type Services struct {
	Tenants         *Tenants
	Users           *Users
	Roles           *Roles
	ServiceAccounts *ServiceAccounts
	Sessions        *Sessions
	Audit           *Audit
}

func New(s *store.Store, passwords *secret.Passwords, now func() time.Time, record func(context.Context, store.AuditEvent) error) Services {
	if now == nil {
		now = time.Now
	}
	deps := &dependencies{s, passwords, now, record}
	return Services{
		Tenants: &Tenants{dependencies: deps}, Users: &Users{dependencies: deps},
		Roles: &Roles{dependencies: deps}, ServiceAccounts: &ServiceAccounts{dependencies: deps},
		Sessions: &Sessions{dependencies: deps}, Audit: &Audit{dependencies: deps},
	}
}

func publicError(err error) error {
	switch {
	case err == nil || errors.Is(err, emailTaken) || errors.Is(err, lastAdmin) || errors.Is(err, guard.ErrScopeEscalation):
		return err
	case errors.Is(err, cask.ErrNotFound):
		return notFound
	case errors.Is(err, cask.ErrBadCursor):
		return veto.Field("page_token", "", func(string) error { return veto.Fail("INVALID_CURSOR", "must be a valid page token") })
	default:
		if _, valid := errors.AsType[*veto.Error](err); valid {
			return err
		}
		return operationFailed
	}
}

// Requests have passed the RPC validator before they reach these services.
func validatedID(value string) uuid.UUID {
	id, _ := uuid.Parse(value)
	return id
}

func (d *dependencies) event(ctx context.Context, tenant, target uuid.UUID, action, kind string) error {
	event := store.AuditEvent{TenantID: &tenant, TargetID: &target, Action: action, TargetKind: kind, Outcome: "success", ActorKind: "system"}
	if claims, ok := seal.FromContext(ctx); ok {
		actor, err := uuid.Parse(claims.Subject)
		if err == nil {
			switch string(claims.Raw["kind"]) {
			case `"user"`:
				event.ActorKind, event.ActorID = "user", &actor
			case `"service"`:
				event.ActorKind, event.ActorID = "service", &actor
			}
		}
	}
	return d.record(ctx, event)
}
