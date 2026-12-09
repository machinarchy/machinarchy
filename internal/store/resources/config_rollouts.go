package resources

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.ConfigRolloutRepository = (*Store)(nil)

func (s *Store) CreateConfigRollout(ctx context.Context, plan *resource.ConfigPlan, rollout *resource.ConfigRollout) error {
	if err := rollout.Validate(); err != nil {
		return err
	}
	if plan == nil || rollout.PlanID != plan.ID || rollout.AssignmentID != plan.AssignmentID || rollout.WorkspaceID != plan.WorkspaceID {
		return fmt.Errorf("%w: a rollout is of its plan", resource.ErrInvalidResource)
	}
	if rollout.ReleasedBatch != 0 || rollout.Version != 1 ||
		(rollout.State != resource.RolloutRunning && rollout.State != resource.RolloutPendingApproval) {
		return fmt.Errorf("%w: a new rollout has released nothing", resource.ErrInvalidResource)
	}
	for _, host := range rollout.Hosts {
		if host.State != resource.RolloutHostPending || host.OperationID != "" {
			return fmt.Errorf("%w: a new rollout has released nothing", resource.ErrInvalidResource)
		}
	}
	environments, err := encodeJSON(rollout.ConfirmedEnvironments)
	if err != nil {
		return err
	}
	approval, err := encodeJSON(rollout.Approval)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "config rollout creation", func(tx *sql.Tx) error {
		// Holds the assignment's row until commit, as an apply does.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
			plan.WorkspaceID, string(plan.AssignmentID), plan.AssignmentVersion)
		if err != nil {
			return fmt.Errorf("lock config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.refuseUnfinishedApply(ctx, tx, plan); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_rollouts(id,workspace_id,assignment_id,plan_id,state,reason,
			batch_size,failure_threshold,released_batch,failures,total_failures,actor_user_id,actor_token_id,
			confirmed_environments,approval,created_at,updated_at,expires_at,version) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
			string(rollout.ID), rollout.WorkspaceID, string(rollout.AssignmentID), string(rollout.PlanID), string(rollout.State), rollout.Reason,
			rollout.BatchSize, rollout.FailureThreshold, rollout.ReleasedBatch, rollout.Failures, rollout.TotalFailures,
			rollout.Actor.UserID, rollout.Actor.APITokenID, environments, approval, sqldialect.Time(rollout.CreatedAt),
			sqldialect.Time(rollout.UpdatedAt), sqldialect.Time(rollout.ExpiresAt), rollout.Version); err != nil {
			return fmt.Errorf("insert config rollout: %w", err)
		}
		for position, host := range rollout.Hosts {
			target, err := encodeJSON(host.Target)
			if err != nil {
				return err
			}
			items, err := encodeJSON(host.Items)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_rollout_hosts(rollout_id,position,host_id,batch,target,items,state,error_class,operation_id)
				VALUES(?,?,?,?,?,?,?,?,?)`), string(rollout.ID), position, string(host.Target.HostID), host.Batch, target, items,
				string(host.State), host.ErrorClass, string(host.OperationID)); err != nil {
				return fmt.Errorf("insert config rollout Host: %w", err)
			}
		}
		return s.audit(ctx, tx, rollout.WorkspaceID, domain.AuditConfigAssignmentRolloutCreated, domain.AuditTargetAssignment, string(rollout.AssignmentID), map[string]string{
			"rollout_id": string(rollout.ID), "plan_id": string(plan.ID), "revision": strconv.FormatUint(plan.Revision, 10),
			"hosts": strconv.Itoa(len(rollout.Hosts)), "batch_size": strconv.Itoa(rollout.BatchSize),
			"failure_threshold": strconv.Itoa(rollout.FailureThreshold), "state": string(rollout.State)})
	})
}

// GetConfigRollout reads a rollout and its Hosts in one statement, so that they
// are of the same moment.
func (s *Store) GetConfigRollout(ctx context.Context, workspaceID int, id resource.ID) (*resource.ConfigRollout, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.assignment_id,r.plan_id,r.state,r.reason,r.batch_size,r.failure_threshold,
		r.released_batch,r.failures,r.total_failures,r.actor_user_id,r.actor_token_id,r.confirmed_environments,r.approval,
		r.created_at,r.updated_at,r.expires_at,r.version,h.batch,h.target,h.items,h.state,h.error_class,h.operation_id
		FROM config_rollouts r JOIN config_rollout_hosts h ON h.rollout_id=r.id
		WHERE r.workspace_id=? AND r.id=? ORDER BY h.position`), workspaceID, string(id))
	if err != nil {
		return nil, fmt.Errorf("read config rollout: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var rollout *resource.ConfigRollout
	for rows.Next() {
		read := resource.ConfigRollout{ID: id, WorkspaceID: workspaceID}
		var host resource.ConfigRolloutHost
		var environments, approval, created, updated, expires, target, items string
		if err := rows.Scan(&read.AssignmentID, &read.PlanID, &read.State, &read.Reason, &read.BatchSize, &read.FailureThreshold,
			&read.ReleasedBatch, &read.Failures, &read.TotalFailures, &read.Actor.UserID, &read.Actor.APITokenID, &environments, &approval,
			&created, &updated, &expires, &read.Version, &host.Batch, &target, &items, &host.State, &host.ErrorClass, &host.OperationID); err != nil {
			return nil, fmt.Errorf("read config rollout: %w", err)
		}
		if rollout == nil {
			if err := decodeJSON(environments, &read.ConfirmedEnvironments); err != nil {
				return nil, err
			}
			if err := decodeJSON(approval, &read.Approval); err != nil {
				return nil, err
			}
			if read.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
				return nil, err
			}
			if read.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
				return nil, err
			}
			if read.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
				return nil, err
			}
			rollout = &read
		}
		if err := decodeJSON(target, &host.Target); err != nil {
			return nil, err
		}
		if err := decodeJSON(items, &host.Items); err != nil {
			return nil, err
		}
		rollout.Hosts = append(rollout.Hosts, host)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read config rollout: %w", err)
	}
	if rollout == nil {
		return nil, resource.ErrConfigRolloutNotFound
	}
	return rollout, nil
}
