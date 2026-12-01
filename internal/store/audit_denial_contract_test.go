package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func testAuthzDenialAudit(t *testing.T, f *fixture) {
	ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{UserID: 1, Username: "ops", APITokenID: 7, RequestID: "req-1", Source: "api"})
	before := len(auditEvents(t, f, 1))
	err := f.stores.AuthzDenials.RecordAuthzDenial(ctx, domain.DeniedAttempt{WorkspaceID: 1, Target: "inventory:write",
		Method: "POST", Route: "/api/v1/environments", Role: domain.RoleReader, Via: "api_token", Suppressed: 3})
	if err != nil {
		t.Fatalf("RecordAuthzDenial() error = %v", err)
	}
	events := auditEvents(t, f, 1)
	if len(events) != before+1 {
		t.Fatalf("events = %d, want %d", len(events), before+1)
	}
	got := events[len(events)-1] // oldest first
	if got.Action != domain.AuditAuthzDenied || got.Outcome != domain.AuditOutcomeDenied || got.TargetType != domain.AuditTargetPermission ||
		got.TargetID != "inventory:write" || got.ActorUserID != 1 || got.ActorTokenID != 7 || got.RequestID != "req-1" {
		t.Errorf("event = %+v", got)
	}
	want := map[string]string{"method": "POST", "route": "/api/v1/environments", "role": string(domain.RoleReader), "via": "api_token", "suppressed": "3"}
	for k, v := range want {
		if got.Details[k] != v {
			t.Errorf("details[%s] = %q, want %q", k, got.Details[k], v)
		}
	}
	if v := mustVerify(t, f); !v.Valid {
		t.Errorf("chain invalid after denial: %+v", v)
	}
	// A denial needs a workspace; nothing is written without one.
	if err := f.stores.AuthzDenials.RecordAuthzDenial(ctx, domain.DeniedAttempt{Target: "x"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("no workspace error = %v, want ErrInvalidInput", err)
	}
	if len(auditEvents(t, f, 1)) != before+1 {
		t.Error("a refused denial changed the trail")
	}
}
