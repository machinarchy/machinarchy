package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/service"
)

func testTokenRejectionAudit(t *testing.T, f *fixture) {
	ctx := context.Background()
	user, err := f.stores.Users.CreateUser(ctx, "rejected", "rejected@example.test", "hash")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	issue := func(name string, expires time.Time) *domain.APIToken {
		t.Helper()
		token := &domain.APIToken{UserID: user.ID, WorkspaceID: user.WorkspaceID, Name: name, Role: domain.RoleReader,
			TokenHash: service.HashAPIToken("mch_pat_" + name), CreatedAt: time.Now(), ExpiresAt: &expires}
		if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
			t.Fatalf("CreateAPIToken(%s) error = %v", name, err)
		}
		return token
	}
	revoked := issue("revoked", time.Now().Add(time.Hour))
	if err := f.stores.Access.RevokeAPIToken(ctx, revoked.ID, user.ID, user.WorkspaceID); err != nil {
		t.Fatalf("RevokeAPIToken() error = %v", err)
	}
	expired := issue("expired", time.Now().Add(50*time.Millisecond))
	time.Sleep(100 * time.Millisecond)

	for _, tc := range []struct {
		token  *domain.APIToken
		reason string
	}{{revoked, domain.TokenRejectedAPIRevoked}, {expired, domain.TokenRejectedAPIExpired}} {
		got, err := f.stores.TokenRejections.IdentifyRejectedAPIToken(ctx, tc.token.TokenHash)
		if err != nil {
			t.Fatalf("IdentifyRejectedAPIToken(%s) error = %v", tc.reason, err)
		}
		if got.Reason != tc.reason || got.APITokenID != tc.token.ID || got.UserID != user.ID || got.WorkspaceID != user.WorkspaceID {
			t.Errorf("identified = %+v, want reason %s", got, tc.reason)
		}
	}
	for _, hash := range []string{service.HashAPIToken("mch_pat_never-issued"), "short"} {
		if _, err := f.stores.TokenRejections.IdentifyRejectedAPIToken(ctx, hash); !errors.Is(err, domain.ErrAPITokenNotFound) {
			t.Errorf("unknown token error = %v, want ErrAPITokenNotFound", err)
		}
	}

	before := len(auditEvents(t, f, user.WorkspaceID))
	err = f.stores.TokenRejections.RecordTokenRejection(ctx, domain.RejectedToken{WorkspaceID: user.WorkspaceID, UserID: user.ID,
		APITokenID: revoked.ID, Reason: domain.TokenRejectedAPIRevoked, Network: "192.0.2.1", Suppressed: 2})
	if err != nil {
		t.Fatalf("RecordTokenRejection() error = %v", err)
	}
	events := auditEvents(t, f, user.WorkspaceID)
	if len(events) != before+1 {
		t.Fatalf("events = %d, want %d", len(events), before+1)
	}
	got := events[len(events)-1] // oldest first
	if got.Action != domain.AuditTokenRejected || got.Outcome != domain.AuditOutcomeDenied || got.ActorUserID != 0 ||
		got.TargetType != domain.AuditTargetAPIToken || got.Details["reason"] != domain.TokenRejectedAPIRevoked ||
		got.Details["network"] != "192.0.2.1" || got.Details["suppressed"] != "2" {
		t.Errorf("event = %+v", got)
	}
	if err := f.stores.TokenRejections.RecordTokenRejection(ctx, domain.RejectedToken{Reason: "x"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("no workspace error = %v, want ErrInvalidInput", err)
	}
	result, err := f.stores.Audit.VerifyAuditChain(ctx, user.WorkspaceID)
	if err != nil || !result.Valid {
		t.Errorf("chain after rejection = %+v, %v", result, err)
	}
}
