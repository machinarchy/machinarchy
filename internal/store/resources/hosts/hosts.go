package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

func (s *Store) CreateHost(ctx context.Context, host *resource.Host) error {
	if host == nil {
		return fmt.Errorf("%w: Host is required", resource.ErrInvalidResource)
	}
	if err := host.Validate(); err != nil {
		return err
	}
	labels, err := encodeJSON(host.Metadata.Labels)
	if err != nil {
		return err
	}
	conditions, err := encodeJSON(host.Status.Conditions)
	if err != nil {
		return err
	}
	accessTarget, err := encodeJSON(host.Spec.AccessTarget)
	if err != nil {
		return err
	}
	if host.Spec.Presence == "" {
		host.Spec.Presence = resource.PresenceManaged
	}
	return s.inTx(ctx, "managed Host creation", func(ctx context.Context, tx *sql.Tx) error {
		if host.Spec.AccessProfileID != "" {
			if err := s.validateHostAccessProfile(ctx, tx, host.Metadata.WorkspaceID, host.Spec.AccessProfileID, true); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO managed_hosts (
		id, workspace_id, environment_id, name, labels, desired_presence, access_profile_id, access_target,
		access_profile_revision, generation, revision, observed_generation, phase, conditions,
		last_observed_at, deletion_timestamp, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			string(host.Metadata.ID), host.Metadata.WorkspaceID, nullablePositiveID(host.Metadata.EnvironmentID), host.Metadata.Name,
			labels, string(host.Spec.Presence), string(host.Spec.AccessProfileID), accessTarget, host.Spec.ProfileRevision,
			host.Metadata.Generation, host.Metadata.Revision, host.Status.ObservedGeneration, string(host.Status.Phase),
			conditions, nullableTimeText(host.Status.LastObservedAt), nullableTimeText(host.Metadata.DeletionTimestamp),
			sqldialect.Time(host.Metadata.CreatedAt), sqldialect.Time(host.Metadata.UpdatedAt))
		if err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return fmt.Errorf("%w: %w", resource.ErrAlreadyExists, err)
			}
			return fmt.Errorf("insert managed Host: %w", err)
		}
		if err := s.writeHostLabels(ctx, tx, host.Metadata.WorkspaceID, host.Metadata.ID, host.Metadata.Labels); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, host.Metadata.WorkspaceID, domain.AuditResourceHostCreated,
			domain.AuditTargetResourceHost, string(host.Metadata.ID), map[string]string{"name": host.Metadata.Name}); err != nil {
			return err
		}
		if err := s.appendHostEvent(ctx, tx, host, eventing.HostCreated, "created"); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) GetHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	if workspaceID <= 0 || id.Validate() != nil {
		return nil, fmt.Errorf("%w: workspace and canonical Host ID are required", resource.ErrInvalidResource)
	}
	return s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
}

// HostEnvironments reads the environments of a set of Hosts with one query
// (the checks of a role in one environment ask on every read of a run).
func (s *Store) HostEnvironments(ctx context.Context, workspaceID domain.WorkspaceID, ids []resource.ID) (map[resource.ID]int, error) {
	out := make(map[resource.ID]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := []any{workspaceID}
	for _, id := range ids {
		args = append(args, string(id))
	}
	// #nosec G202 -- only placeholders are added; the IDs are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT id, environment_id FROM managed_hosts
		WHERE workspace_id = ? AND id IN (`+placeholders(len(ids))+`)`), args...)
	if err != nil {
		return nil, fmt.Errorf("query Host environments: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query host environments") }()
	for rows.Next() {
		var id string
		var environment sql.NullInt64
		if err := rows.Scan(&id, &environment); err != nil {
			return nil, fmt.Errorf("read Host environment: %w", err)
		}
		out[resource.ID(id)] = int(environment.Int64)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Host environments: %w", err)
	}
	return out, nil
}

const hostColumns = `id, workspace_id, environment_id, name, labels, desired_presence, access_profile_id, access_target,
		access_profile_revision, generation, revision, observed_generation, phase, conditions,
		last_observed_at, deletion_timestamp, created_at, updated_at, observed_host_keys`

func (s *Store) getHost(ctx context.Context, q queryRower, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	host, err := scanHost(q.QueryRowContext(ctx, s.bind(`SELECT `+hostColumns+` FROM managed_hosts WHERE workspace_id = ? AND id = ?`), workspaceID, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostNotFound
	}
	return host, err
}

func scanHost(row rowScanner) (*resource.Host, error) {
	var host resource.Host
	var labelsText, conditionsText, presence, profileID, accessTarget, phase, observedKeys string
	var environmentID sql.NullInt64
	var lastObserved, deletion sql.NullString
	var created, updated string
	err := row.Scan(
		&host.Metadata.ID, &host.Metadata.WorkspaceID, &environmentID, &host.Metadata.Name,
		&labelsText, &presence, &profileID, &accessTarget, &host.Spec.ProfileRevision, &host.Metadata.Generation,
		&host.Metadata.Revision, &host.Status.ObservedGeneration, &phase, &conditionsText,
		&lastObserved, &deletion, &created, &updated, &observedKeys)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("read managed Host: %w", err)
	}
	if environmentID.Valid {
		host.Metadata.EnvironmentID = int(environmentID.Int64)
	}
	host.Spec.Presence = resource.DesiredPresence(presence)
	host.Spec.AccessProfileID = resource.ID(profileID)
	if err := decodeJSON(accessTarget, &host.Spec.AccessTarget); err != nil {
		return nil, err
	}
	host.Status.Phase = resource.HostPhase(phase)
	if err := decodeJSON(labelsText, &host.Metadata.Labels); err != nil {
		return nil, err
	}
	if err := decodeJSON(conditionsText, &host.Status.Conditions); err != nil {
		return nil, err
	}
	if err := decodeJSON(observedKeys, &host.Status.ObservedHostKeys); err != nil {
		return nil, err
	}
	if host.Status.LastObservedAt, err = sqldialect.ParseNullTime(lastObserved); err != nil {
		return nil, err
	}
	if host.Metadata.DeletionTimestamp, err = sqldialect.ParseNullTime(deletion); err != nil {
		return nil, err
	}
	if host.Metadata.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, fmt.Errorf("parse managed Host creation time: %w", err)
	}
	if host.Metadata.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, fmt.Errorf("parse managed Host update time: %w", err)
	}
	if err := host.Validate(); err != nil {
		return nil, fmt.Errorf("stored managed Host violates domain invariants: %w", err)
	}
	return &host, nil
}

// ListHosts returns one keyset page of Hosts ordered by ID, in a single query.
func (s *Store) ListHosts(ctx context.Context, filter resource.HostListFilter) ([]resource.Host, error) {
	if filter.WorkspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", resource.ErrInvalidResource)
	}
	query := `SELECT ` + hostColumns + ` FROM managed_hosts WHERE workspace_id = ?`
	args := []any{filter.WorkspaceID}
	if filter.EnvironmentID > 0 {
		query += ` AND environment_id = ?`
		args = append(args, filter.EnvironmentID)
	}
	if filter.Phase != "" {
		query += ` AND phase = ?`
		args = append(args, string(filter.Phase))
	}
	if filter.After != "" {
		query += ` AND id > ?`
		args = append(args, string(filter.After))
	}
	labelSQL, labelArgs := labelConditions(filter.WorkspaceID, filter.Labels)
	query += labelSQL
	args = append(args, labelArgs...)
	if len(filter.Lookup) > 0 {
		ids := make([]any, 0, len(filter.Lookup))
		names := make([]any, 0, len(filter.Lookup))
		for _, entry := range filter.Lookup {
			entry = strings.TrimSpace(entry)
			ids = append(ids, entry)
			names = append(names, strings.ToLower(entry))
		}
		query += ` AND (id IN (` + placeholders(len(ids)) + `) OR LOWER(name) IN (` + placeholders(len(names)) + `))`
		args = append(append(args, ids...), names...)
	}
	query += ` ORDER BY id LIMIT ?`
	args = append(args, resource.PageLimit(filter.Limit))
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list managed Hosts: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query list hosts") }()
	hosts := make([]resource.Host, 0)
	for rows.Next() {
		host, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, *host)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate managed Hosts: %w", err)
	}
	return hosts, nil
}

func (s *Store) UpdateHostSpec(ctx context.Context, cmd resource.UpdateHostSpecCommand) error {
	workspaceID, id, expectedRevision, expectedGeneration, spec, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.ExpectedGeneration, cmd.Spec, cmd.Now
	host, err := s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
	if err != nil {
		return err
	}
	if host.Metadata.Revision != expectedRevision || host.Metadata.Generation != expectedGeneration {
		return resource.ErrConflict
	}
	if err := host.UpdateSpec(expectedGeneration, spec, now); err != nil {
		return err
	}
	if host.Spec.AccessProfileID != "" {
		if err := s.validateHostAccessProfile(ctx, s.core.Reader(ctx), workspaceID, host.Spec.AccessProfileID, false); err != nil {
			return err
		}
	}
	if host.Metadata.Revision == expectedRevision {
		return nil
	}
	eventType, change := eventing.HostSpecChanged, "spec-changed"
	if host.Spec.Presence == resource.PresenceAbsent {
		eventType, change = eventing.HostDeletionRequested, "deletion-requested"
	}
	return s.writeHost(ctx, host, expectedRevision, false, domain.AuditResourceHostUpdated, nil, eventType, change, nil)
}

// TrustHostKeys pins host key fingerprints (resource.Host.TrustHostKeys).
// Trust is part of the spec: the generation changes and a spec-changed event
// makes the Host controller verify the Host again. source names who trusted
// the keys ("owner" or "tofu") in the audit event.
func (s *Store) TrustHostKeys(ctx context.Context, cmd resource.TrustHostKeysCommand) error {
	workspaceID, id, expectedRevision, fingerprints, replace, source, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.Fingerprints, cmd.Replace, cmd.Source, cmd.Now
	host, err := s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
	if err != nil {
		return err
	}
	previous := strings.Join(host.Spec.AccessTarget.Trust, " ")
	if err := host.TrustHostKeys(expectedRevision, fingerprints, replace, now); err != nil {
		return err
	}
	details := map[string]string{"source": source, "fingerprints": strings.Join(fingerprints, " ")}
	if previous != "" {
		details["replaced"] = previous
	}
	var fence *resource.LeaseFence
	if value, ok := resource.LeaseFenceFromContext(ctx); ok {
		fence = &value
	}
	return s.writeHost(ctx, host, expectedRevision, false, domain.AuditResourceHostKeyTrusted, details, eventing.HostSpecChanged, "host-keys-trusted", fence)
}

func (s *Store) UpdateHostMetadata(ctx context.Context, cmd resource.UpdateHostMetadataCommand) error {
	workspaceID, id, expectedRevision, name, environmentID, labels, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.Name, cmd.EnvironmentID, cmd.Labels, cmd.Now
	host, err := s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
	if err != nil {
		return err
	}
	if host.Metadata.Revision != expectedRevision {
		return resource.ErrConflict
	}
	if err := host.UpdateMetadata(expectedRevision, name, environmentID, labels, now); err != nil {
		return err
	}
	return s.writeHost(ctx, host, expectedRevision, true, domain.AuditResourceHostUpdated, nil, "", "", nil)
}

func (s *Store) ObserveHost(ctx context.Context, cmd resource.ObserveHostCommand) error {
	workspaceID, id, expectedGeneration, phase, conditions, keys, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedGeneration, cmd.Phase, cmd.Conditions, cmd.Keys, cmd.Now
	host, err := s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
	if err != nil {
		return err
	}
	previousReason := resource.ReadyReason(host.Status.Conditions)
	if err := host.Observe(expectedGeneration, phase, conditions, keys, now); err != nil {
		return err
	}
	var fence *resource.LeaseFence
	if value, ok := resource.LeaseFenceFromContext(ctx); ok {
		fence = &value
	}
	if s.dialect == sqldialect.PostgreSQL && fence == nil {
		return resource.ErrLeaseRequired
	}
	// A reconcile's status is not audited (automatic, AUDIT/20 F20-05); a
	// host newly presenting a different key is.
	action, details := "", map[string]string(nil)
	if reason := resource.ReadyReason(host.Status.Conditions); reason == "HostKeyChanged" && previousReason != reason {
		presented := make([]string, 0, len(host.Status.ObservedHostKeys))
		for _, key := range host.Status.ObservedHostKeys {
			presented = append(presented, key.Fingerprint)
		}
		action = domain.AuditResourceHostKeyChanged
		details = map[string]string{"presented": strings.Join(presented, " "), "trusted": strings.Join(host.Spec.AccessTarget.Trust, " ")}
	}
	return s.writeHost(ctx, host, host.Metadata.Revision-1, false, action, details, "", "", fence)
}

// MarkHostProbe records that no result stands for the Host's checks
// (ADR-074 §4). Like a reconcile's status, it is not audited.
func (s *Store) MarkHostProbe(ctx context.Context, cmd resource.MarkHostProbeCommand) error {
	workspaceID, id, expectedGeneration, reason, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedGeneration, cmd.Reason, cmd.Now
	host, err := s.getHost(ctx, s.core.Reader(ctx), workspaceID, id)
	if err != nil {
		return err
	}
	if host.Metadata.Generation != expectedGeneration {
		return resource.ErrConflict
	}
	if !host.MarkProbe(reason, now) {
		return nil
	}
	expected := host.Metadata.Revision
	host.Metadata.Revision++
	host.Metadata.UpdatedAt = now.UTC()
	var fence *resource.LeaseFence
	if value, ok := resource.LeaseFenceFromContext(ctx); ok {
		fence = &value
	}
	if s.dialect == sqldialect.PostgreSQL && fence == nil {
		return resource.ErrLeaseRequired
	}
	return s.writeHost(ctx, host, expected, false, "", nil, "", "", fence)
}

func (s *Store) writeHost(ctx context.Context, host *resource.Host, expectedRevision uint64, labelsChanged bool, auditAction string, auditDetails map[string]string,
	eventType, eventChange string, fence *resource.LeaseFence) error {
	labels, err := encodeJSON(host.Metadata.Labels)
	if err != nil {
		return err
	}
	conditions, err := encodeJSON(host.Status.Conditions)
	if err != nil {
		return err
	}
	accessTarget, err := encodeJSON(host.Spec.AccessTarget)
	if err != nil {
		return err
	}
	observedKeys, err := encodeJSON(host.Status.ObservedHostKeys)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "managed Host update", func(ctx context.Context, tx *sql.Tx) error {
		// First, as whoever plans for the Host or deletes it does.
		if err := s.core.LockRows(ctx, tx, "managed_hosts", "NO KEY UPDATE", host.Metadata.WorkspaceID, host.Metadata.ID); err != nil {
			return err
		}
		if eventType == eventing.HostSpecChanged && host.Spec.AccessProfileID != "" {
			if err := s.validateHostAccessProfile(ctx, tx, host.Metadata.WorkspaceID, host.Spec.AccessProfileID, true); err != nil {
				return err
			}
		}
		if fence != nil {
			if err := s.verifyLeaseFence(ctx, tx, *fence, host.Metadata.WorkspaceID, host.Metadata.ID); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE managed_hosts SET environment_id = ?, labels = ?,
		desired_presence = ?, access_profile_id = ?, access_profile_revision = ?, access_target = ?, generation = ?, revision = ?,
		observed_generation = ?, phase = ?, conditions = ?, last_observed_at = ?, deletion_timestamp = ?, updated_at = ?,
		observed_host_keys = ?
		WHERE workspace_id = ? AND id = ? AND revision = ?`), nullablePositiveID(host.Metadata.EnvironmentID), labels,
			string(host.Spec.Presence), string(host.Spec.AccessProfileID), host.Spec.ProfileRevision, accessTarget,
			host.Metadata.Generation, host.Metadata.Revision, host.Status.ObservedGeneration, string(host.Status.Phase),
			conditions, nullableTimeText(host.Status.LastObservedAt), nullableTimeText(host.Metadata.DeletionTimestamp),
			sqldialect.Time(host.Metadata.UpdatedAt), observedKeys, host.Metadata.WorkspaceID, string(host.Metadata.ID), expectedRevision)
		if err != nil {
			return fmt.Errorf("update managed Host: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		return s.recordHostWrite(ctx, tx, host, labelsChanged, auditAction, auditDetails, eventType, eventChange)
	})
}

// recordHostWrite writes what goes with an update of a Host.
func (s *Store) recordHostWrite(ctx context.Context, tx *sql.Tx, host *resource.Host, labelsChanged bool, auditAction string,
	auditDetails map[string]string, eventType, eventChange string) error {
	if labelsChanged {
		if err := s.writeHostLabels(ctx, tx, host.Metadata.WorkspaceID, host.Metadata.ID, host.Metadata.Labels); err != nil {
			return err
		}
	}
	// auditAction "" marks a write that is not audited: a reconcile's status
	// update (AUDIT/20 F20-05). A host key change is still audited.
	if auditAction != "" {
		if auditDetails == nil {
			auditDetails = map[string]string{}
		}
		auditDetails["generation"] = fmt.Sprint(host.Metadata.Generation)
		if err := s.audit(ctx, tx, host.Metadata.WorkspaceID, auditAction, domain.AuditTargetResourceHost,
			string(host.Metadata.ID), auditDetails); err != nil {
			return err
		}
	}
	if eventType != "" {
		if err := s.appendHostEvent(ctx, tx, host, eventType, eventChange); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteHost(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expectedRevision uint64) error {
	return s.inTx(ctx, "managed Host deletion", func(ctx context.Context, tx *sql.Tx) error {
		if s.dialect == sqldialect.PostgreSQL {
			var lockedID string
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT id FROM managed_hosts WHERE workspace_id=? AND id=? FOR UPDATE`), workspaceID, string(id)).Scan(&lockedID); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return resource.ErrHostNotFound
				}
				return fmt.Errorf("lock managed Host for deletion: %w", err)
			}
		}
		host, err := s.getHost(ctx, tx, workspaceID, id)
		if err != nil {
			return err
		}
		if host.Metadata.Revision != expectedRevision {
			return resource.ErrConflict
		}
		if err := s.requireIdleHost(ctx, tx, workspaceID, id); err != nil {
			return err
		}
		if fence, ok := resource.LeaseFenceFromContext(ctx); ok {
			if err := s.verifyLeaseFence(ctx, tx, fence, workspaceID, id); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, workspaceID, domain.AuditResourceHostDeleted,
			domain.AuditTargetResourceHost, string(id), map[string]string{"name": host.Metadata.Name}); err != nil {
			return err
		}
		// Before the deletion takes the agent's binding with it.
		if err := s.endWhatEndsWithHost(ctx, tx, workspaceID, id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM managed_hosts WHERE workspace_id = ? AND id = ? AND revision = ?`),
			workspaceID, string(id), expectedRevision)
		if err != nil {
			return fmt.Errorf("delete managed Host: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		deleted := *host
		deleted.Metadata.Revision = expectedRevision + 1
		if err := s.appendHostEvent(ctx, tx, &deleted, eventing.HostDeleted, "deleted"); err != nil {
			return err
		}
		return nil
	})
}

// endWhatEndsWithHost deletes the relationships of a Host that is being removed
// and revokes its agent's identity (ADR-134 §5).
func (s *Store) endWhatEndsWithHost(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID) error {
	if err := s.deleteHostRelationshipsOf(ctx, tx, workspaceID, id); err != nil {
		return err
	}
	ended, err := EndAgentIdentities(ctx, tx, s.dialect, string(id), "", time.Now())
	if err != nil {
		return err
	}
	for _, agent := range ended {
		if err := s.audit(ctx, tx, workspaceID, domain.AuditAgentRevoked, domain.AuditTargetAgent, agent,
			map[string]string{"host_id": string(id), "reason": "host removed"}); err != nil {
			return err
		}
	}
	return nil
}

// requireIdleHost refuses the deletion of a Host with unfinished Operations.
func (s *Store) requireIdleHost(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID) error {
	var activeOperations int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(DISTINCT o.id) FROM operations o JOIN operation_targets t ON t.operation_id=o.id
		WHERE o.workspace_id=? AND t.host_id=? AND o.state IN (?,?,?,?)`), workspaceID, string(id), string(resource.OperationPendingApproval), string(resource.OperationQueued),
		string(resource.OperationRunning), string(resource.OperationCancelRequested)).Scan(&activeOperations); err != nil {
		return fmt.Errorf("check active Operations before Host deletion: %w", err)
	}
	if activeOperations > 0 {
		return resource.ErrHostHasRuns
	}
	return nil
}

func (s *Store) appendHostEvent(ctx context.Context, tx *sql.Tx, host *resource.Host, eventType, change string) error {
	var correlationID string
	var actor *eventing.Actor
	if source, ok := domain.AuditActorFrom(ctx); ok {
		correlationID = source.RequestID
		if source.UserID > 0 || source.APITokenID > 0 {
			actor = &eventing.Actor{UserID: source.UserID, APITokenID: source.APITokenID}
		}
	}
	event, err := eventing.NewHostEvent(eventType, host.Metadata.WorkspaceID, eventing.Subject{
		Kind: "host", ID: host.Metadata.ID, Generation: host.Metadata.Generation, Revision: host.Metadata.Revision,
	}, change, host.Metadata.UpdatedAt, correlationID, correlationID, actor)
	if err != nil {
		return fmt.Errorf("construct Host integration event: %w", err)
	}
	return core.InsertHostEvent(ctx, tx, s.bind, event)
}

// RequestHostRecheck asks the Control Manager to reconcile a Host soon: a run
// failed in a way that suggests its observed state is stale (it could not
// connect), so waiting for the next periodic scan would leave it Ready for
// minutes (AUDIT G-13C-01). It changes no Host field. A Host that no longer
// exists is not an error.
func (s *Store) RequestHostRecheck(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, reason string) error {
	if workspaceID <= 0 || id.Validate() != nil {
		return fmt.Errorf("%w: workspace and canonical Host ID are required", resource.ErrInvalidResource)
	}
	return s.inTx(ctx, "Host recheck", func(ctx context.Context, tx *sql.Tx) error {
		host, err := s.getHost(ctx, tx, workspaceID, id)
		if errors.Is(err, resource.ErrHostNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// The event is dated now: it is delivered at once, and retention counts
		// from it.
		host.Metadata.UpdatedAt = time.Now().UTC()
		if err := s.appendHostEvent(ctx, tx, host, eventing.HostSpecChanged, reason); err != nil {
			return err
		}
		return nil
	})
}
