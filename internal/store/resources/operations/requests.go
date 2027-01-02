package operations

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// maxListedEnvironments bounds how many environments an audit event names.
const maxListedEnvironments = 20

func environmentList(names []string) string {
	if more := len(names) - maxListedEnvironments; more > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:maxListedEnvironments], ", "), more)
	}
	return strings.Join(names, ", ")
}

// checkRequest holds a request for a run to the limits of its author (ADR-139
// §8), counted here and under a lock, so that two at once do not pass. Whoever
// was removed in the meantime asks for nothing.
func (s *Store) checkRequest(ctx context.Context, tx *sql.Tx, operation *resource.Operation) error {
	if !operation.Requested {
		return nil
	}
	if operation.Status.State != resource.OperationPendingApproval || operation.CreatedBy.UserID <= 0 || operation.CreatedBy.APITokenID != 0 {
		return fmt.Errorf("%w: only a person asks for a run, and it waits for an owner", resource.ErrInvalidResource)
	}
	if err := core.LockMembers(ctx, tx, s.dialect, operation.WorkspaceID); err != nil {
		return err
	}
	var member, waiting, asked int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT
		(SELECT COUNT(*) FROM workspace_memberships WHERE workspace_id = ? AND user_id = ?),
		(SELECT COUNT(*) FROM operations WHERE workspace_id = ? AND actor_user_id = ? AND requested = TRUE AND state = ?),
		(SELECT COUNT(*) FROM operations WHERE workspace_id = ? AND actor_user_id = ? AND requested = TRUE AND created_at > ?)`),
		operation.WorkspaceID, operation.CreatedBy.UserID,
		operation.WorkspaceID, operation.CreatedBy.UserID, string(resource.OperationPendingApproval),
		operation.WorkspaceID, operation.CreatedBy.UserID, sqldialect.Time(operation.CreatedAt.Add(-domain.RunRequestWindow))).
		Scan(&member, &waiting, &asked); err != nil {
		return fmt.Errorf("count the requests of a member: %w", err)
	}
	switch {
	case member == 0:
		return domain.ErrPermissionDenied
	case waiting >= domain.MaxWaitingRunRequests:
		return fmt.Errorf("%w: %d of yours wait for an owner; cancel one or wait until one is decided", domain.ErrRunRequestLimit, waiting)
	case asked >= domain.MaxRunRequests:
		return fmt.Errorf("%w: you asked %d times in the last 24 hours; ask again later", domain.ErrRunRequestLimit, asked)
	}
	return nil
}
