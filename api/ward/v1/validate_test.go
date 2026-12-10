package wardv1

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
)

func assertViolation(t *testing.T, err error, field, reason string) {
	t.Helper()
	validation, ok := errors.AsType[*veto.Error](err)
	if !ok || len(validation.Violations) != 1 ||
		validation.Violations[0].Field != field || validation.Violations[0].Reason != reason {
		t.Fatalf("expected a single %s violation for %s", reason, field)
	}
}

func TestTenantSlugRule(t *testing.T) {
	for _, name := range []string{"a", "0", "platform", "a-9", "a" + strings.Repeat("-", 38) + "b"} {
		if err := veto.Field("slug", name, tenantSlugRule); err != nil {
			t.Fatal("valid tenant slug was rejected")
		}
	}
	for _, name := range []string{"", "a-", "-a", "a_b", "A", "a" + strings.Repeat("-", 39) + "b"} {
		assertViolation(t, veto.Field("slug", name, tenantSlugRule), "slug", "INVALID_FORMAT")
	}
}

func TestScopeNameRule(t *testing.T) {
	if err := validateScopes(nil); err != nil {
		t.Fatal("an empty scope list must be accepted")
	}
	if err := validateScopes([]string{"ward.users.read", "orders_1.item.read_2"}); err != nil {
		t.Fatal("a well-formed scope must be accepted")
	}
	for _, name := range []string{"", "ward", "ward.", "ward..read", "ward.2read", "ward.Users", "ward.user-name"} {
		assertViolation(t, validateScopes([]string{"orders.read", name}), "scopes[1]", "INVALID_FORMAT")
	}
}

func TestPageSizeRule(t *testing.T) {
	for _, size := range []int32{0, 1, 50, 100} {
		if err := veto.Field("page_size", size, pageSizeRule); err != nil {
			t.Fatal("valid page size was rejected")
		}
	}
	for _, size := range []int32{-1, 101} {
		assertViolation(t, veto.Field("page_size", size, pageSizeRule), "page_size", "OUT_OF_RANGE")
	}
}

func TestOrderByRule(t *testing.T) {
	rule := orderByRule(cask.Sorts{"created": "created_at", "email": "email"})
	for _, order := range []string{"", "created", "-created,email"} {
		if err := veto.Field("order_by", order, rule); err != nil {
			t.Fatal("valid sort was rejected")
		}
	}
	for _, order := range []string{"unsupported-value", "email,-email"} {
		err := veto.Field("order_by", order, rule)
		assertViolation(t, err, "order_by", "INVALID_SORT")
		if strings.Contains(err.Error(), order) {
			t.Fatal("invalid sort value was included in the public error")
		}
	}
}

func TestSortViolationPublicProblem(t *testing.T) {
	err := veto.Field("order_by", "unsupported-value", orderByRule(cask.Sorts{"created": "created_at"}))
	problem := trans.Public(err)
	if problem == nil || problem.Status != http.StatusBadRequest || problem.Code != trans.InvalidArgument || len(problem.Details) != 1 {
		t.Fatal("invalid sort did not produce an HTTP 400 with field details")
	}
	var detail struct {
		Type            string `json:"@type"`
		FieldViolations []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"fieldViolations"`
	}
	if err := json.Unmarshal(problem.Details[0], &detail); err != nil ||
		detail.Type != "type.googleapis.com/google.rpc.BadRequest" || len(detail.FieldViolations) != 1 ||
		detail.FieldViolations[0].Field != "order_by" || detail.FieldViolations[0].Reason != "INVALID_SORT" {
		t.Fatal("invalid sort lost its public field or reason")
	}
}
