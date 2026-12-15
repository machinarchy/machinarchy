package operations

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// AuditExecutorPrepare implements resource.ExecutorPrepareAuditor.
func (s *Store) AuditExecutorPrepare(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID, details map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin executor prepare audit: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "executor prepare audit")
	if err := s.audit(ctx, tx, workspaceID, domain.AuditExecutorPrepare, domain.AuditTargetResourceHost, string(hostID), details); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit executor prepare audit: %w", err)
	}
	return nil
}
