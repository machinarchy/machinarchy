package accounts

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.AuthzDenialStore = (*Store)(nil)

// RecordAuthzDenial implements domain.AuthzDenialStore.
func (s *Store) RecordAuthzDenial(ctx context.Context, attempt domain.DeniedAttempt) error {
	details := map[string]string{"method": attempt.Method, "route": attempt.Route, "role": string(attempt.Role), "via": attempt.Via}
	if attempt.Suppressed > 0 {
		details["suppressed"] = fmt.Sprint(attempt.Suppressed)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin authz denial audit: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "record authz denial")
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: attempt.WorkspaceID, Action: domain.AuditAuthzDenied,
		TargetType: domain.AuditTargetPermission, TargetID: attempt.Target, Outcome: domain.AuditOutcomeDenied, Details: details}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit authz denial audit: %w", err)
	}
	return nil
}
