// Package runtimeconfig persists the global runtime configuration revisions and process
// status using the selected Machinarchy SQL database.
package runtimeconfig

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	rc "github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

type auditAppender func(context.Context, *sql.Tx, domain.AuditEvent) error

type Store struct {
	db          *sql.DB
	dialect     sqldialect.Dialect
	logger      *slog.Logger
	appendAudit auditAppender
}

// New returns a store whose changes are audited by appendAudit, in the same
// transaction as the change (ADR-083).
func New(db *sql.DB, d sqldialect.Dialect, logger *slog.Logger,
	appendAudit func(context.Context, *sql.Tx, domain.AuditEvent) error) (*Store, error) {
	if db == nil || !d.Valid() || appendAudit == nil {
		return nil, errors.New("runtime configuration store requires SQL database, supported dialect and audit appender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, dialect: d, logger: logger, appendAudit: appendAudit}, nil
}
func (s *Store) bind(q string) string { return s.dialect.Bind(q) }
func ts(t time.Time) string           { return sqldialect.Time(t) }

func (s *Store) Seed(ctx context.Context, c rc.Config) (rc.Revision, error) {
	if err := c.Validate(); err != nil {
		return rc.Revision{}, err
	}
	doc, err := json.Marshal(c)
	if err != nil {
		return rc.Revision{}, err
	}
	sum, err := c.Checksum()
	if err != nil {
		return rc.Revision{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return rc.Revision{}, err
	}
	defer sqldialect.Rollback(tx, s.logger, "Seed")
	var rev uint64
	err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM runtime_config_head WHERE id = 1")).Scan(&rev)
	if err == nil {
		var r rc.Revision
		err = scanRevision(tx.QueryRowContext(ctx, s.bind("SELECT revision,schema_version,document,checksum,created_at,created_by,change_note FROM runtime_config_revisions WHERE revision = ?"), rev), &r)
		if err != nil {
			return r, err
		}
		if e := tx.Commit(); e != nil {
			return r, e
		}
		return r, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return rc.Revision{}, err
	}
	now := time.Now().UTC()
	// Replicas starting together all find no head. The insert waits for the
	// first one to commit and then does nothing for the others.
	inserted, err := tx.ExecContext(ctx, s.bind("INSERT INTO runtime_config_revisions(revision,schema_version,document,checksum,created_at,created_by,change_note) VALUES(1,?,?,?,?,0,'bootstrap defaults') ON CONFLICT (revision) DO NOTHING"), c.SchemaVersion, string(doc), sum, ts(now))
	if err != nil {
		return rc.Revision{}, err
	}
	rows, err := inserted.RowsAffected()
	if err != nil {
		return rc.Revision{}, err
	}
	if rows == 0 {
		if err := tx.Rollback(); err != nil {
			return rc.Revision{}, err
		}
		return s.Current(ctx)
	}
	if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO runtime_config_head(id,revision) VALUES(1,1)")); err != nil {
		return rc.Revision{}, err
	}
	if err = s.audit(domain.WithAuditActor(ctx, domain.AuditActor{Source: "bootstrap"}), tx, 0,
		domain.AuditRuntimeConfigSeeded, domain.AuditTargetRuntimeConfig, "1", revisionDetails(1, c.SchemaVersion, sum)); err != nil {
		return rc.Revision{}, err
	}
	if err = tx.Commit(); err != nil {
		return rc.Revision{}, err
	}
	return rc.Revision{Revision: 1, SchemaVersion: c.SchemaVersion, Config: c, Checksum: sum, CreatedAt: now, ChangeNote: "bootstrap defaults"}, nil
}
func (s *Store) Current(ctx context.Context) (rc.Revision, error) {
	var r rc.Revision
	err := scanRevision(s.db.QueryRowContext(ctx, s.bind(`SELECT r.revision,r.schema_version,r.document,r.checksum,r.created_at,r.created_by,r.change_note FROM runtime_config_head h JOIN runtime_config_revisions r ON r.revision=h.revision WHERE h.id=1`)), &r)
	return r, err
}
func (s *Store) GetRevision(ctx context.Context, revision uint64) (rc.Revision, error) {
	var r rc.Revision
	err := scanRevision(s.db.QueryRowContext(ctx, s.bind("SELECT revision,schema_version,document,checksum,created_at,created_by,change_note FROM runtime_config_revisions WHERE revision=?"), revision), &r)
	return r, err
}
func (s *Store) ListRevisions(ctx context.Context, limit int, before uint64) ([]rc.Revision, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("revision list limit must be between 1 and 200")
	}
	q := `SELECT revision,schema_version,document,checksum,created_at,created_by,change_note FROM runtime_config_revisions`
	args := []any{}
	if before > 0 {
		q += ` WHERE revision < ?`
		args = append(args, before)
	}
	q += ` ORDER BY revision DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query revision list") }()
	out := make([]rc.Revision, 0, limit)
	for rows.Next() {
		var r rc.Revision
		if err = scanRevision(rows, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) Publish(ctx context.Context, expected uint64, c rc.Config, actor int, note string, restoredFrom uint64) (rc.Revision, error) {
	if err := c.Validate(); err != nil {
		return rc.Revision{}, err
	}
	if len(note) > 512 {
		return rc.Revision{}, fmt.Errorf("change note exceeds 512 characters")
	}
	doc, err := json.Marshal(c)
	if err != nil {
		return rc.Revision{}, err
	}
	sum, err := c.Checksum()
	if err != nil {
		return rc.Revision{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return rc.Revision{}, err
	}
	defer sqldialect.Rollback(tx, s.logger, "Publish")

	if s.dialect == sqldialect.PostgreSQL {
		var lock uint64
		if err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM runtime_config_head WHERE id=1 FOR UPDATE")).Scan(&lock); err != nil {
			return rc.Revision{}, err
		}
	}
	var current uint64
	if err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM runtime_config_head WHERE id=1")).Scan(&current); err != nil {
		return rc.Revision{}, err
	}
	if current != expected {
		return rc.Revision{}, rc.ErrConflict
	}
	next := current + 1
	now := time.Now().UTC()
	if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO runtime_config_revisions(revision,schema_version,document,checksum,created_at,created_by,change_note) VALUES(?,?,?,?,?,?,?)"), next, c.SchemaVersion, string(doc), sum, ts(now), actor, note); err != nil {
		return rc.Revision{}, err
	}
	res, err := tx.ExecContext(ctx, s.bind("UPDATE runtime_config_head SET revision=? WHERE id=1 AND revision=?"), next, expected)
	if err != nil {
		return rc.Revision{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return rc.Revision{}, fmt.Errorf("read updated configuration head count: %w", err)
	}
	if n != 1 {
		return rc.Revision{}, rc.ErrConflict
	}
	details := revisionDetails(next, c.SchemaVersion, sum)
	if restoredFrom > 0 {
		details["restored_from"] = fmt.Sprint(restoredFrom)
	}
	if err = s.audit(ctx, tx, actor, domain.AuditRuntimeConfigPublished, domain.AuditTargetRuntimeConfig, fmt.Sprint(next), details); err != nil {
		return rc.Revision{}, err
	}
	if err = s.configEvent(ctx, tx, next, now, actor); err != nil {
		return rc.Revision{}, err
	}
	if err = tx.Commit(); err != nil {
		return rc.Revision{}, err
	}
	return rc.Revision{Revision: next, SchemaVersion: c.SchemaVersion, Config: c, Checksum: sum, CreatedAt: now, CreatedBy: actor, ChangeNote: note}, nil
}
func (s *Store) configEvent(ctx context.Context, tx *sql.Tx, rev uint64, now time.Time, actor int) error {
	eventID, err := resource.NewResourceID()
	if err != nil {
		return err
	}
	subjectID := resource.ID("00000000-0000-4000-8000-000000000001")
	payload, err := json.Marshal(map[string]uint64{"revision": rev})
	if err != nil {
		return fmt.Errorf("marshal revision payload: %w", err)
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_events(event_id,event_type,schema_version,occurred_at,producer,workspace_id,subject_kind,subject_id,subject_generation,subject_revision,correlation_id,causation_id,actor_user_id,actor_token_id,payload,created_at) VALUES(?,?,?,?,?,1,?,?,?,?,?,?,?,?,?,?)`), string(eventID), eventing.ConfigurationChanged, 1, ts(now), "machinarchy.configuration", "runtime-config", string(subjectID), rev, rev, "", "", actor, nil, string(payload), ts(now))
	if err != nil {
		return err
	}
	nowNS := now.UTC().UnixNano()
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_deliveries(event_id,consumer_group,attempts,available_at_ns,delivered_at_ns) VALUES(?,?,0,?,?)`), string(eventID), "runtime-config-notification", nowNS, nowNS)
	return err
}

func (s *Store) RecordProcessStatus(ctx context.Context, v rc.ProcessStatus) error {
	if v.ProcessID == "" || v.Role == "" {
		return errors.New("process status identity is required")
	}
	var success any
	if v.LastSuccess != nil {
		success = ts(*v.LastSuccess)
	}
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO runtime_config_process_status(process_id,role,applied_revision,attempted_revision,last_success,last_error_class,heartbeat,started_revision) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(process_id) DO UPDATE SET role=excluded.role,applied_revision=excluded.applied_revision,attempted_revision=excluded.attempted_revision,last_success=COALESCE(excluded.last_success,runtime_config_process_status.last_success),last_error_class=excluded.last_error_class,heartbeat=excluded.heartbeat,started_revision=CASE WHEN excluded.started_revision>0 THEN excluded.started_revision ELSE runtime_config_process_status.started_revision END`), v.ProcessID, v.Role, v.AppliedRevision, v.AttemptedRevision, success, v.LastErrorClass, ts(v.Heartbeat), v.StartedRevision)
	return err
}
func (s *Store) ProcessStatuses(ctx context.Context, since time.Time) ([]rc.ProcessStatus, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT process_id,role,applied_revision,attempted_revision,last_success,last_error_class,heartbeat,started_revision FROM runtime_config_process_status WHERE heartbeat>=? ORDER BY role,process_id`), ts(since))
	if err != nil {
		return nil, err
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query process statuses") }()

	out := []rc.ProcessStatus{}
	for rows.Next() {
		var v rc.ProcessStatus
		var success sql.NullString
		var heartbeat string
		if err = rows.Scan(&v.ProcessID, &v.Role, &v.AppliedRevision, &v.AttemptedRevision, &success, &v.LastErrorClass, &heartbeat, &v.StartedRevision); err != nil {
			return nil, err
		}
		//nolint:errcheck // Timestamp is generated internally in RFC3339Nano format.
		v.Heartbeat, _ = time.Parse(time.RFC3339Nano, heartbeat)
		if success.Valid {
			//nolint:errcheck // Timestamp is generated internally in RFC3339Nano format.
			t, _ := time.Parse(time.RFC3339Nano, success.String)
			v.LastSuccess = &t
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) ConfigChangedAfter(ctx context.Context, revision uint64) (bool, error) {
	var changed bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM outbox_events WHERE event_type=? AND subject_kind='runtime-config' AND subject_revision>?)`), eventing.ConfigurationChanged, revision).Scan(&changed)
	return changed, err
}

type scanner interface{ Scan(...any) error }

func scanRevision(row scanner, r *rc.Revision) error {
	var doc, created string
	if err := row.Scan(&r.Revision, &r.SchemaVersion, &doc, &r.Checksum, &created, &r.CreatedBy, &r.ChangeNote); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return rc.ErrNotFound
		}
		return err
	}
	if err := json.Unmarshal([]byte(doc), &r.Config); err != nil {
		return fmt.Errorf("decode runtime configuration revision %d: %w", r.Revision, err)
	}
	//nolint:errcheck // Timestamp is generated internally in RFC3339Nano format.
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return nil
}

// audit appends to the chain of the default workspace, because runtime
// configuration and secrets are installation-wide (ADR-083). actor is kept only
// when ctx carries none. Details must never hold secret values, key material,
// secret names or change notes.
func (s *Store) audit(ctx context.Context, tx *sql.Tx, actor int, action, targetType, target string, details map[string]string) error {
	return s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: actor,
		Action: action, TargetType: targetType, TargetID: target, Details: details})
}

func revisionDetails(revision uint64, schemaVersion any, checksum string) map[string]string {
	return map[string]string{"revision": fmt.Sprint(revision), "schema_version": fmt.Sprint(schemaVersion), "checksum": checksum}
}
