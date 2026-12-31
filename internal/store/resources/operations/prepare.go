package operations

import (
	"context"
	"database/sql"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// AuditExecutorPrepare implements resource.ExecutorPrepareAuditor.
func (s *Store) AuditExecutorPrepare(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID, details map[string]string) error {
	return s.auditHost(ctx, workspaceID, domain.AuditExecutorPrepare, hostID, details)
}

// AuditExecutorPrepared implements resource.ExecutorPrepareAuditor.
func (s *Store) AuditExecutorPrepared(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID, details map[string]string) error {
	return s.auditHost(ctx, workspaceID, domain.AuditExecutorPrepared, hostID, details)
}

func (s *Store) auditHost(ctx context.Context, workspaceID domain.WorkspaceID, action string, hostID resource.ID, details map[string]string) error {
	return s.inTx(ctx, "executor prepare audit", func(ctx context.Context, tx *sql.Tx) error {
		return s.audit(ctx, tx, workspaceID, action, domain.AuditTargetResourceHost, string(hostID), details)
	})
}

// RecordExecutorLines implements resource.ExecutorLinesRecorder.
func (s *Store) RecordExecutorLines(ctx context.Context, workspaceID domain.WorkspaceID, issued []resource.IssuedLines) error {
	return s.inTx(ctx, "executor lines audit", func(ctx context.Context, tx *sql.Tx) error {
		for _, one := range issued {
			if err := s.audit(ctx, tx, workspaceID, domain.AuditExecutorLinesIssued, domain.AuditTargetResourceHost, string(one.HostID), one.Details); err != nil {
				return err
			}
		}
		return nil
	})
}
