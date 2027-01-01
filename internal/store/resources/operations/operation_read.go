package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// GetOperation reads an Operation with the output of all its targets.
func (s *Store) GetOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	var operation *resource.Operation
	err := s.readOperation(ctx, workspaceID, id, func(tx *sql.Tx) error {
		var err error
		if operation, err = s.readOperationRow(ctx, tx, workspaceID, id, nil); err != nil {
			return err
		}
		targets, err := s.readTargets(ctx, tx, operation, nil)
		if err != nil {
			return err
		}
		return setTargets(operation, targets)
	})
	if err != nil {
		return nil, err
	}
	return operation, nil
}

// RefreshOperation implements resource.OperationViewReader.
func (s *Store) RefreshOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, previous *resource.OperationView) (*resource.OperationView, error) {
	known := map[resource.ID]string{}
	targets := map[resource.ID]resource.OperationTarget{}
	var spec *resource.OperationSpec
	if previous != nil {
		if previous.Operation.WorkspaceID != workspaceID || previous.Operation.ID != id {
			return nil, fmt.Errorf("%w: the view is of another Operation", resource.ErrInvalidResource)
		}
		spec = &previous.Operation.Spec // it never changes
		for i, target := range previous.Operation.Status.Targets {
			known[target.Spec.HostID], targets[target.Spec.HostID] = previous.Versions[i], target
		}
	}
	view := &resource.OperationView{}
	err := s.readOperation(ctx, workspaceID, id, func(tx *sql.Tx) error {
		var err error
		if view.Operation, err = s.readOperationRow(ctx, tx, workspaceID, id, spec); err != nil {
			return err
		}
		versions, err := s.targetVersions(ctx, tx, id)
		if err != nil {
			return err
		}
		var changed []resource.ID
		for _, target := range view.Operation.Spec.Targets {
			version := versions[target.HostID]
			view.Versions = append(view.Versions, version)
			if before, ok := known[target.HostID]; !ok || before != version {
				changed = append(changed, target.HostID)
			}
		}
		if len(changed) > 0 {
			read, err := s.readTargets(ctx, tx, view.Operation, changed)
			if err != nil {
				return err
			}
			for hostID, target := range read {
				targets[hostID] = target
			}
		}
		return setTargets(view.Operation, targets)
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}

// readOperation runs read in one read-only transaction: separate reads could
// see the Operation still Queued and a target a worker has already moved,
// which fails validation (a torn view).
func (s *Store) readOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, read func(*sql.Tx) error) error {
	if workspaceID <= 0 || id.Validate() != nil {
		return fmt.Errorf("%w: workspace and Operation ID are required", resource.ErrInvalidResource)
	}
	options := &sql.TxOptions{ReadOnly: true}
	if s.dialect == sqldialect.PostgreSQL {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, options)
	if err != nil {
		return fmt.Errorf("begin Operation read: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "Operation read")
	return read(tx)
}

// readOperationRow reads the Operation without its targets' status. A spec
// that is known already is not decrypted again.
func (s *Store) readOperationRow(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID, spec *resource.OperationSpec) (*resource.Operation, error) {
	var operation resource.Operation
	var state, encrypted, conditionsText string
	var cancelAsked bool
	var created, scheduledFor string
	var started, finished sql.NullString
	err := tx.QueryRowContext(ctx, s.bind(`SELECT id, workspace_id, state, revision,
		actor_user_id, actor_token_id, spec_encrypted, cancel_asked, conditions, created_at, started_at, finished_at, idempotency_key, schedule_id, scheduled_for, owner_kind, owner_id, requested
		FROM operations WHERE workspace_id = ? AND id = ?`), workspaceID, string(id)).Scan(
		&operation.ID, &operation.WorkspaceID, &state, &operation.Revision,
		&operation.CreatedBy.UserID, &operation.CreatedBy.APITokenID, &encrypted, &cancelAsked, &conditionsText,
		&created, &started, &finished, &operation.IdempotencyKey, &operation.ScheduleID, &scheduledFor,
		&operation.OwnerKind, &operation.OwnerID, &operation.Requested)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrOperationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read Operation: %w", err)
	}
	if operation.ScheduledFor, err = parseScheduledFor(scheduledFor); err != nil {
		return nil, err
	}
	if spec != nil {
		operation.Spec = *spec
	} else {
		plain, err := s.cipher.Open(ctx, encrypted, dataAAD(columnSpec, workspaceID, string(id), ""))
		if err != nil {
			return nil, fmt.Errorf("decrypt Operation spec: %w", err)
		}
		if err := json.Unmarshal(plain, &operation.Spec); err != nil {
			return nil, fmt.Errorf("decode Operation spec: %w", err)
		}
	}
	if err := decodeJSON(conditionsText, &operation.Status.Conditions); err != nil {
		return nil, err
	}
	operation.Status.State, operation.Status.CancelAsked = resource.OperationState(state), cancelAsked
	if operation.Status.Approval, err = s.readApproval(ctx, tx, operation.ID); err != nil {
		return nil, err
	}
	if operation.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, fmt.Errorf("parse Operation creation time: %w", err)
	}
	if operation.StartedAt, err = sqldialect.ParseNullTime(started); err != nil {
		return nil, err
	}
	if operation.FinishedAt, err = sqldialect.ParseNullTime(finished); err != nil {
		return nil, err
	}
	return &operation, nil
}

// targetVersions returns a value for each target that changes whenever what
// GetOperation returns of it does, without reading any output. The result of a
// target and its expiry change only together with the columns read here. The
// progress of a running one changes alone; the end of a sealed value is its
// authentication tag, which is new each time it is written.
func (s *Store) targetVersions(ctx context.Context, tx *sql.Tx, id resource.ID) (map[resource.ID]string, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT host_id, state, attempts, output_expired, launch,
		CASE WHEN state = ? THEN substr(live, length(live) - 43) ELSE '' END
		FROM operation_targets WHERE operation_id = ?`), string(resource.TargetRunning), string(id))
	if err != nil {
		return nil, fmt.Errorf("read Operation target versions: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query Operation target versions") }()
	versions := map[resource.ID]string{}
	for rows.Next() {
		var hostID, state, launch, live string
		var attempts int
		var expired bool
		if err := rows.Scan(&hostID, &state, &attempts, &expired, &launch, &live); err != nil {
			return nil, fmt.Errorf("scan Operation target version: %w", err)
		}
		versions[resource.ID(hostID)] = fmt.Sprintf("%s/%d/%t/%s/%s", state, attempts, expired, launch, live)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Operation target versions: %w", err)
	}
	return versions, nil
}

// readTargets reads targets with their output: those of hosts, or all when
// hosts is nil.
func (s *Store) readTargets(ctx context.Context, tx *sql.Tx, operation *resource.Operation, hosts []resource.ID) (map[resource.ID]resource.OperationTarget, error) {
	query := `SELECT host_id, host_generation, display_name,
		access_profile_id, access_profile_revision, state, exit_code, output, error_class, launch, live, output_expired, attempts
		FROM operation_targets WHERE operation_id = ?`
	args := []any{string(operation.ID)}
	if hosts != nil {
		query += ` AND host_id IN (?` + strings.Repeat(`, ?`, len(hosts)-1) + `)`
		for _, hostID := range hosts {
			args = append(args, string(hostID))
		}
	}
	rows, err := tx.QueryContext(ctx, s.bind(query+` ORDER BY host_id`), args...)
	if err != nil {
		return nil, fmt.Errorf("read Operation targets: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query get operation") }()
	byHost := make(map[resource.ID]resource.OperationTargetSpec, len(operation.Spec.Targets))
	for _, target := range operation.Spec.Targets {
		byHost[target.HostID] = target
	}
	targets := make(map[resource.ID]resource.OperationTarget, len(operation.Spec.Targets))
	for rows.Next() {
		target, err := s.scanTarget(ctx, rows, operation, byHost)
		if err != nil {
			return nil, err
		}
		targets[target.Spec.HostID] = target
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Operation targets: %w", err)
	}
	return targets, nil
}

func (s *Store) scanTarget(ctx context.Context, rows *sql.Rows, operation *resource.Operation, byHost map[resource.ID]resource.OperationTargetSpec) (resource.OperationTarget, error) {
	var none resource.OperationTarget
	var hostID, displayName, profileID, targetState, output, errorClass, launchText, liveText string
	var generation, profileRevision uint64
	var exitCode sql.NullInt64
	var expired bool
	var attempts int
	if err := rows.Scan(&hostID, &generation, &displayName, &profileID, &profileRevision, &targetState, &exitCode, &output, &errorClass, &launchText, &liveText, &expired, &attempts); err != nil {
		return none, fmt.Errorf("scan Operation target: %w", err)
	}
	launch, live, err := s.decodeDetached(ctx, operation.WorkspaceID, string(operation.ID), hostID, launchText, liveText)
	if err != nil {
		return none, err
	}
	if output != "" {
		plainOutput, err := s.cipher.Open(ctx, output, dataAAD(columnOutput, operation.WorkspaceID, string(operation.ID), hostID))
		if err != nil {
			return none, fmt.Errorf("decrypt Operation target output: %w", err)
		}
		output = string(plainOutput)
	}
	spec, ok := byHost[resource.ID(hostID)]
	if !ok || spec.HostGeneration != generation || spec.DisplayName != displayName || spec.AccessProfileID != resource.ID(profileID) || spec.AccessProfileRevision != profileRevision {
		return none, errors.New("stored Operation target does not match immutable spec")
	}
	target := resource.OperationTarget{Spec: spec, State: resource.TargetState(targetState), Launch: launch, Live: live, OutputExpired: expired, Attempts: attempts}
	if live != nil {
		target.Progress = live.Summary()
	}
	if exitCode.Valid || output != "" || errorClass != "" {
		target.Result = &resource.TargetResult{Output: output, ErrorClass: resource.ErrorClass(errorClass)}
		var streams storedStreams
		if json.Unmarshal([]byte(output), &streams) == nil && (streams.Stdout != "" || streams.Stderr != "") {
			target.Result.Output = ""
			target.Result.Stdout, target.Result.Stderr = streams.Stdout, streams.Stderr
			target.Result.StdoutBytes, target.Result.StderrBytes, target.Result.Truncated = streams.StdoutBytes, streams.StderrBytes, streams.Truncated
		}
		if exitCode.Valid {
			value := int(exitCode.Int64)
			target.Result.ExitCode = &value
		}
	}
	return target, nil
}

// setTargets puts the targets into the Operation in the order of its spec.
func setTargets(operation *resource.Operation, targets map[resource.ID]resource.OperationTarget) error {
	for _, spec := range operation.Spec.Targets {
		target, ok := targets[spec.HostID]
		if !ok {
			return fmt.Errorf("stored Operation target %s is missing", spec.HostID)
		}
		operation.Status.Targets = append(operation.Status.Targets, target)
	}
	if err := operation.Validate(); err != nil {
		return fmt.Errorf("stored Operation violates domain invariants: %w", err)
	}
	return nil
}
