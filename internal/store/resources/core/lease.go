package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

func (c *Core) VerifyLeaseFence(ctx context.Context, tx *sql.Tx, fence resource.LeaseFence, workspaceID domain.WorkspaceID, id resource.ID) error {
	if c.Dialect != sqldialect.PostgreSQL || (fence.Kind != "host" && fence.Kind != "operation") || fence.WorkspaceID != workspaceID || fence.ID != string(id) || fence.Token == 0 {
		return resource.ErrLeaseRequired
	}
	var token, expiresAt int64
	err := tx.QueryRowContext(ctx, `SELECT fencing_token, expires_at_ns FROM resource_leases
		WHERE resource_kind = $1 AND workspace_id = $2 AND resource_id = $3 FOR UPDATE`,
		fence.Kind, fence.WorkspaceID, fence.ID).Scan(&token, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.ErrLeaseRequired
	}
	if err != nil {
		return fmt.Errorf("verify resource lease fence: %w", err)
	}
	if token < 0 || uint64(token) != fence.Token || expiresAt <= time.Now().UTC().UnixNano() {
		return resource.ErrLeaseRequired
	}
	return nil
}

func NullablePositiveID(value int) any {
	if value <= 0 {
		return nil
	}
	return value
}
