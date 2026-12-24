package operations

import (
	"context"
	"database/sql"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// AuditExecutorPrepare implements resource.ExecutorPrepareAuditor.
func (s *Store) AuditExecutorPrepare(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID, details map[string]string) error {
	return s.inTx(ctx, "executor prepare audit", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.audit(ctx, tx, workspaceID, domain.AuditExecutorPrepare, domain.AuditTargetResourceHost, string(hostID), details); err != nil {
			return err
		}
		return nil
	})
}
