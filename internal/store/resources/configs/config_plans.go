package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) CreateConfigPlan(ctx context.Context, plan *resource.ConfigPlan, operations []*resource.Operation,
	policies *resource.ConfigPolicyResult) error {
	if plan == nil || plan.ID.Validate() != nil || plan.WorkspaceID <= 0 || plan.AssignmentID.Validate() != nil {
		return fmt.Errorf("%w: invalid config plan", resource.ErrInvalidResource)
	}
	body, err := encodeJSON(plan)
	if err != nil {
		return err
	}
	var policyBody string
	if policies != nil {
		if policyBody, err = encodeJSON(policies); err != nil {
			return err
		}
	}
	// Sealed before the transaction: SQLite has one writer.
	sealed := make([]sealedOperation, len(operations))
	for i, operation := range operations {
		if operation == nil || operation.WorkspaceID != plan.WorkspaceID {
			return fmt.Errorf("%w: a plan's Operations are of its workspace", resource.ErrInvalidResource)
		}
		if sealed[i], err = s.sealOperation(ctx, operation); err != nil {
			return err
		}
	}
	return s.inTx(ctx, "config plan creation", func(ctx context.Context, tx *sql.Tx) error {
		// Holds the assignment's row until commit, so that two requests cannot
		// both find no plan running.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
			plan.WorkspaceID, string(plan.AssignmentID), plan.AssignmentVersion)
		if err != nil {
			return fmt.Errorf("lock config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.refuseUnfinishedPlan(ctx, tx, plan.WorkspaceID, plan.AssignmentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_plans(id,workspace_id,assignment_id,body,created_at) VALUES(?,?,?,?,?)`),
			string(plan.ID), plan.WorkspaceID, string(plan.AssignmentID), body, sqldialect.Time(plan.CreatedAt)); err != nil {
			return fmt.Errorf("insert config plan: %w", err)
		}
		if policies != nil {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_plan_policy_results(plan_id,body) VALUES(?,?)`),
				string(plan.ID), policyBody); err != nil {
				return fmt.Errorf("insert config policy result: %w", err)
			}
		}
		if err := s.lockTargets(ctx, tx, operations); err != nil {
			return err
		}
		for i, operation := range operations {
			if err := s.insertOperation(ctx, tx, operation, sealed[i]); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_plan_operations(plan_id,operation_id) VALUES(?,?)`),
				string(plan.ID), string(operation.ID)); err != nil {
				return fmt.Errorf("insert config plan Operation: %w", err)
			}
		}
		return s.audit(ctx, tx, plan.WorkspaceID, domain.AuditConfigAssignmentPlanned, domain.AuditTargetAssignment, string(plan.AssignmentID), map[string]string{
			"plan_id": string(plan.ID), "revision": strconv.FormatUint(plan.Revision, 10),
			"hosts": strconv.Itoa(len(plan.Hosts)), "operations": strconv.Itoa(len(operations))})
	})
}

func (s *Store) CreateConfigApply(ctx context.Context, plan *resource.ConfigPlan, operations []*resource.Operation,
	decision *resource.ConfigPolicyDecision) error {
	if plan == nil || plan.ID.Validate() != nil || plan.AssignmentID.Validate() != nil || len(operations) == 0 {
		return fmt.Errorf("%w: invalid config apply", resource.ErrInvalidResource)
	}
	// Sealed before the transaction: SQLite has one writer.
	sealed := make([]sealedOperation, len(operations))
	hosts := 0
	for i, operation := range operations {
		if operation == nil || operation.WorkspaceID != plan.WorkspaceID {
			return fmt.Errorf("%w: a plan's Operations are of its workspace", resource.ErrInvalidResource)
		}
		var err error
		if sealed[i], err = s.sealOperation(ctx, operation); err != nil {
			return err
		}
		hosts += len(operation.Spec.Targets)
	}
	return s.inTx(ctx, "config apply creation", func(ctx context.Context, tx *sql.Tx) error {
		// Holds the assignment's row until commit, so that two requests cannot
		// both find no apply running.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
			plan.WorkspaceID, string(plan.AssignmentID), plan.AssignmentVersion)
		if err != nil {
			return fmt.Errorf("lock config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.requirePlan(ctx, tx, plan.WorkspaceID, plan.ID); err != nil {
			return err
		}
		if err := s.refuseUnfinishedApply(ctx, tx, plan); err != nil {
			return err
		}
		if err := s.lockTargets(ctx, tx, operations); err != nil {
			return err
		}
		for i, operation := range operations {
			if err := s.insertOperation(ctx, tx, operation, sealed[i]); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_apply_operations(operation_id,plan_id) VALUES(?,?)`),
				string(operation.ID), string(plan.ID)); err != nil {
				return fmt.Errorf("insert config apply Operation: %w", err)
			}
		}
		if err := s.insertConfigPolicyDecision(ctx, tx, decision); err != nil {
			return err
		}
		return s.audit(ctx, tx, plan.WorkspaceID, domain.AuditConfigAssignmentApplied, domain.AuditTargetAssignment, string(plan.AssignmentID), map[string]string{
			"plan_id": string(plan.ID), "revision": strconv.FormatUint(plan.Revision, 10),
			"hosts": strconv.Itoa(hosts), "operations": strconv.Itoa(len(operations))})
	})
}

// refuseUnfinishedPlan refuses while an observation of the assignment is
// unfinished. The caller holds the assignment's row.
func (s *Store) refuseUnfinishedPlan(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, assignmentID resource.ID) error {
	var running int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_plans p
		JOIN config_plan_operations po ON po.plan_id=p.id JOIN operations o ON o.id=po.operation_id
		WHERE p.workspace_id=? AND p.assignment_id=? AND o.state IN (?,?,?,?)`),
		workspaceID, string(assignmentID), string(resource.OperationPendingApproval), string(resource.OperationQueued),
		string(resource.OperationRunning), string(resource.OperationCancelRequested)).Scan(&running); err != nil {
		return fmt.Errorf("find running config plans: %w", err)
	}
	if running > 0 {
		return resource.ErrConfigPlanInProgress
	}
	return nil
}

// refuseUnfinishedApply refuses while a rollout, an apply or a workflow run
// that applies the plan's assignment is unfinished. The caller holds the assignment's row.
func (s *Store) refuseUnfinishedApply(ctx context.Context, tx *sql.Tx, plan *resource.ConfigPlan) error {
	var rollouts int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_rollouts WHERE workspace_id=? AND assignment_id=? AND state NOT IN (?,?)`),
		plan.WorkspaceID, string(plan.AssignmentID), string(resource.RolloutCompleted), string(resource.RolloutAborted)).Scan(&rollouts); err != nil {
		return fmt.Errorf("find unfinished config rollouts: %w", err)
	}
	if rollouts > 0 {
		return resource.ErrConfigRolloutInProgress
	}
	var runs int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM workflow_runs r JOIN workflow_run_plans p ON p.run_id=r.id
		WHERE r.workspace_id=? AND p.assignment_id=? AND p.applies=1 AND r.state NOT IN (?,?)`),
		plan.WorkspaceID, string(plan.AssignmentID), string(resource.WorkflowRunCompleted), string(resource.WorkflowRunAborted)).Scan(&runs); err != nil {
		return fmt.Errorf("find unfinished workflow runs: %w", err)
	}
	if runs > 0 {
		return resource.ErrConfigApplyInProgress
	}
	var running int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_plans p
		JOIN config_apply_operations a ON a.plan_id=p.id JOIN operations o ON o.id=a.operation_id
		WHERE p.workspace_id=? AND p.assignment_id=? AND o.state IN (?,?,?,?)`),
		plan.WorkspaceID, string(plan.AssignmentID), string(resource.OperationPendingApproval), string(resource.OperationQueued),
		string(resource.OperationRunning), string(resource.OperationCancelRequested)).Scan(&running); err != nil {
		return fmt.Errorf("find running config applies: %w", err)
	}
	if running > 0 {
		return resource.ErrConfigApplyInProgress
	}
	return nil
}

func (s *Store) GetConfigPlan(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	return s.configPlan(ctx, `SELECT body FROM config_plans WHERE workspace_id=? AND id=?`, workspaceID, id)
}

func (s *Store) GetConfigPolicyResult(ctx context.Context, workspaceID domain.WorkspaceID, planID resource.ID) (*resource.ConfigPolicyResult, error) {
	var body string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT r.body FROM config_plan_policy_results r JOIN config_plans p ON p.id=r.plan_id
		WHERE p.workspace_id=? AND p.id=?`), workspaceID, string(planID)).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config policy result: %w", err)
	}
	result := resource.NewConfigPolicyResult()
	if err := decodeJSON(body, result); err != nil {
		return nil, err
	}
	return result, nil
}

// ConfigPlanByOperationQuery finds the plan an Operation observes for.
// Exported so a test can check its plan.
const ConfigPlanByOperationQuery = `SELECT p.body FROM config_plans p JOIN config_plan_operations o ON o.plan_id=p.id
		WHERE p.workspace_id=? AND o.operation_id=?`

func (s *Store) GetConfigPlanByOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	return s.configPlan(ctx, ConfigPlanByOperationQuery, workspaceID, operationID)
}

func (s *Store) GetConfigPlanByApplyOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	return s.configPlan(ctx, `SELECT p.body FROM config_plans p JOIN config_apply_operations a ON a.plan_id=p.id
		WHERE p.workspace_id=? AND a.operation_id=?`, workspaceID, operationID)
}

// ListConfigApplyOperations returns the Operations of the latest apply of a
// plan: those created at the same instant, and, where that apply is a rollout,
// those of all its batches. A workflow run counts as a rollout does.
func (s *Store) ListConfigApplyOperations(ctx context.Context, workspaceID domain.WorkspaceID, planID resource.ID) ([]resource.ID, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT a.operation_id FROM config_apply_operations a
		JOIN config_plans p ON p.id=a.plan_id JOIN operations o ON o.id=a.operation_id
		WHERE p.workspace_id=? AND a.plan_id=? AND (o.created_at=(SELECT MAX(latest.created_at) FROM config_apply_operations b
				JOIN operations latest ON latest.id=b.operation_id WHERE b.plan_id=a.plan_id)
			OR (o.owner_kind IN (?,?) AND o.owner_id IN (SELECT latest.owner_id FROM config_apply_operations b
				JOIN operations latest ON latest.id=b.operation_id WHERE b.plan_id=a.plan_id AND latest.owner_kind IN (?,?)
				AND latest.created_at=(SELECT MAX(newest.created_at) FROM config_apply_operations c
					JOIN operations newest ON newest.id=c.operation_id WHERE c.plan_id=a.plan_id))))
		ORDER BY o.created_at,a.operation_id`), workspaceID, string(planID), resource.RolloutOwnerKind, resource.WorkflowRunOwnerKind,
		resource.RolloutOwnerKind, resource.WorkflowRunOwnerKind)
	if err != nil {
		return nil, fmt.Errorf("list config apply Operations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []resource.ID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read config apply Operation: %w", err)
		}
		ids = append(ids, resource.ID(id))
	}
	return ids, rows.Err()
}

func (s *Store) ListConfigPlans(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID, limit int) ([]resource.ConfigPlan, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT body FROM config_plans WHERE workspace_id=? AND assignment_id=?
		ORDER BY created_at DESC,id DESC LIMIT ?`), workspaceID, string(assignmentID), limit)
	if err != nil {
		return nil, fmt.Errorf("list config plans: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var plans []resource.ConfigPlan
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("read config plan: %w", err)
		}
		var plan resource.ConfigPlan
		if err := decodeJSON(body, &plan); err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	return plans, rows.Err()
}

func (s *Store) GetLatestConfigHostApply(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID resource.ID) (resource.ID, error) {
	var id string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT a.operation_id FROM config_apply_operations a
		JOIN config_plans p ON p.id=a.plan_id JOIN operations o ON o.id=a.operation_id
		JOIN operation_targets t ON t.operation_id=a.operation_id
		WHERE p.workspace_id=? AND p.assignment_id=? AND t.host_id=?
		ORDER BY o.created_at DESC,a.operation_id DESC LIMIT 1`), workspaceID, string(assignmentID), string(hostID)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", resource.ErrConfigApplyNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find the latest config apply of a Host: %w", err)
	}
	return resource.ID(id), nil
}

func (s *Store) configPlan(ctx context.Context, query string, workspaceID domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	var body string
	err := s.db.QueryRowContext(ctx, s.bind(query), workspaceID, string(id)).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigPlanNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read config plan: %w", err)
	}
	var plan resource.ConfigPlan
	if err := decodeJSON(body, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}
