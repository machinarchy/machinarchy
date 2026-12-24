package configs

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// AuditSecretResolution records a configuration secret about to be sent to a
// Host.
func (s *Store) AuditSecretResolution(ctx context.Context, cmd resource.AuditSecretResolutionCommand) error {
	workspaceID, secretID, version, hostID, operationID := cmd.WorkspaceID, cmd.SecretID, cmd.Version, cmd.HostID, cmd.OperationID
	return s.inTx(ctx, "secret resolution audit", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.audit(ctx, tx, workspaceID, domain.AuditSecretResolved, domain.AuditTargetSecret, secretID, map[string]string{
			"version": strconv.FormatInt(version, 10), "host_id": string(hostID), "operation_id": string(operationID)}); err != nil {
			return err
		}
		return nil
	})
}
