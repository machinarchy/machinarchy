package resources

import (
	"context"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.SecretResolutionAuditor = (*Store)(nil)

// AuditSecretResolution records a configuration secret about to be sent to a
// Host.
func (s *Store) AuditSecretResolution(ctx context.Context, workspaceID int, secretID string, version int64, hostID, operationID resource.ID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin secret resolution audit: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "secret resolution audit")
	if err := s.audit(ctx, tx, workspaceID, domain.AuditSecretResolved, domain.AuditTargetSecret, secretID, map[string]string{
		"version": strconv.FormatInt(version, 10), "host_id": string(hostID), "operation_id": string(operationID)}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit secret resolution audit: %w", err)
	}
	return nil
}
