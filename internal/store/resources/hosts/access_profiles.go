package hosts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

func (s *Store) CreateAccessProfile(ctx context.Context, profile *resource.AccessProfile, revision resource.AccessProfileRevision) error {
	if profile == nil || profile.Validate() != nil || revision.Validate() != nil || revision.ProfileID != profile.ID || revision.WorkspaceID != profile.WorkspaceID || revision.Revision != 1 {
		return fmt.Errorf("%w: invalid initial Access Profile", resource.ErrInvalidResource)
	}
	doc, checksum, err := profileDocument(revision.Spec)
	if err != nil {
		return err
	}
	revision.Checksum = checksum
	return s.inTx(ctx, "Access Profile creation", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.freeAccessProfileName(ctx, tx, profile.WorkspaceID, profile.Name); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO access_profiles(id,workspace_id,name,description,current_revision,created_at,updated_at,created_by) VALUES(?,?,?,?,?,?,?,?)`), string(profile.ID), profile.WorkspaceID, profile.Name, profile.Description, 1, sqldialect.Time(profile.CreatedAt), sqldialect.Time(profile.UpdatedAt), profile.CreatedBy)
		if err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return fmt.Errorf("%w: %w", resource.ErrAlreadyExists, err)
			}
			return fmt.Errorf("insert Access Profile: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO access_profile_revisions(profile_id,workspace_id,revision,document,checksum,created_at,created_by) VALUES(?,?,?,?,?,?,?)`), string(profile.ID), profile.WorkspaceID, 1, doc, checksum, sqldialect.Time(revision.CreatedAt), revision.CreatedBy); err != nil {
			return fmt.Errorf("insert initial Access Profile revision: %w", err)
		}
		if err := s.accessProfileAuditAndEvent(ctx, tx, profile.WorkspaceID, *profile, revision, true); err != nil {
			return err
		}
		return nil
	})
}

// freeAccessProfileName renames a deleted profile that still holds name, so
// the name can be used again. History keeps referring to it by ID.
func (s *Store) freeAccessProfileName(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, name string) error {
	var id string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT id FROM access_profiles WHERE workspace_id=? AND name=? AND deleted_at IS NOT NULL`), workspaceID, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up Access Profile name: %w", err)
	}
	suffix := " (removed " + id + ")"
	if keep := 128 - len(suffix); len(name) > keep { // the limit of AccessProfile.Validate
		name = strings.ToValidUTF8(name[:max(keep, 0)], "")
	}
	if _, err = tx.ExecContext(ctx, s.bind(`UPDATE access_profiles SET name=? WHERE workspace_id=? AND id=?`), name+suffix, workspaceID, id); err != nil {
		return fmt.Errorf("rename removed Access Profile: %w", err)
	}
	return nil
}

const accessProfileColumns = `id,workspace_id,name,description,current_revision,created_at,updated_at,created_by,deleted_at`

func (s *Store) GetAccessProfile(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	if workspaceID <= 0 || id.Validate() != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	p, err := scanAccessProfile(s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT `+accessProfileColumns+` FROM access_profiles WHERE workspace_id=? AND id=?`), workspaceID, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrAccessProfileNotFound
	}
	return p, err
}

// ListAccessProfiles returns live profiles ordered by ID, after the given ID.
func (s *Store) ListAccessProfiles(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.AccessProfile, error) {
	if workspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", resource.ErrInvalidResource)
	}
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+accessProfileColumns+` FROM access_profiles
		WHERE workspace_id=? AND deleted_at IS NULL AND id > ? ORDER BY id LIMIT ?`), workspaceID, string(after), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list Access Profiles: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query list access profiles") }()
	profiles := make([]resource.AccessProfile, 0)
	for rows.Next() {
		p, err := scanAccessProfile(rows)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Access Profiles: %w", err)
	}
	return profiles, nil
}

func scanAccessProfile(row rowScanner) (*resource.AccessProfile, error) {
	var p resource.AccessProfile
	var created, updated string
	var deleted sql.NullString
	err := row.Scan(&p.ID, &p.WorkspaceID, &p.Name, &p.Description, &p.CurrentRevision, &created, &updated, &p.CreatedBy, &deleted)
	if err != nil {
		return nil, err
	}
	if p.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, err
	}
	if deleted.Valid {
		t, e := time.Parse(time.RFC3339Nano, deleted.String)
		if e != nil {
			return nil, e
		}
		p.DeletedAt = &t
	}
	if err = p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) GetAccessProfileRevision(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
	var r resource.AccessProfileRevision
	var doc, created string
	err := s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT profile_id,workspace_id,revision,document,checksum,created_at,created_by FROM access_profile_revisions WHERE workspace_id=? AND profile_id=? AND revision=?`), workspaceID, string(id), revision).Scan(&r.ProfileID, &r.WorkspaceID, &r.Revision, &doc, &r.Checksum, &created, &r.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrAccessProfileNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(doc), &r.Spec); err != nil {
		return nil, fmt.Errorf("decode Access Profile revision: %w", err)
	}
	if r.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, err
	}
	if err = r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) UpdateAccessProfile(ctx context.Context, cmd resource.UpdateAccessProfileCommand) (*resource.AccessProfileRevision, error) {
	workspaceID, id, expected, spec, actor, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.Spec, cmd.ActorID, cmd.Now
	p, err := s.GetAccessProfile(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	if p.DeletedAt != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	if p.CurrentRevision != expected {
		return nil, resource.ErrConflict
	}
	before, err := s.GetAccessProfileRevision(ctx, workspaceID, id, expected)
	if err != nil {
		return nil, err
	}
	r, err := p.NextRevision(expected, spec, actor, now)
	if err != nil {
		return nil, err
	}
	doc, sum, err := profileDocument(r.Spec)
	if err != nil {
		return nil, err
	}
	r.Checksum = sum
	return txn.Value(ctx, s.db, s.logger, "Access Profile revision", func(ctx context.Context, tx *sql.Tx) (*resource.AccessProfileRevision, error) {
		query := `SELECT current_revision FROM access_profiles WHERE workspace_id=? AND id=?`
		if s.dialect == sqldialect.PostgreSQL {
			query += " FOR UPDATE"
		}
		var current uint64
		if err := tx.QueryRowContext(ctx, s.bind(query), workspaceID, string(id)).Scan(&current); errors.Is(err, sql.ErrNoRows) {
			return nil, resource.ErrAccessProfileNotFound
		} else if err != nil {
			return nil, fmt.Errorf("lock Access Profile %s: %w", id, err)
		}
		if current != expected {
			return nil, resource.ErrConflict
		}
		if err := s.staysDefault(ctx, tx, workspaceID, id, r.Spec); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO access_profile_revisions(profile_id,workspace_id,revision,document,checksum,created_at,created_by) VALUES(?,?,?,?,?,?,?)`), string(id), workspaceID, r.Revision, doc, sum, sqldialect.Time(now), actor); err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE access_profiles SET current_revision=?,updated_at=? WHERE workspace_id=? AND id=? AND current_revision=? AND deleted_at IS NULL`), r.Revision, sqldialect.Time(now), workspaceID, string(id), expected)
		if err != nil {
			return nil, err
		}
		if err := sqldialect.RowsAffected(res, resource.ErrConflict); err != nil {
			return nil, err
		}
		if err := s.accessProfileAuditAndEvent(ctx, tx, workspaceID, *p, r, false); err != nil {
			return nil, err
		}
		if before != nil && before.Spec.Credential.ID != "" && before.Spec.Credential.ID == spec.Credential.ID &&
			before.Spec.Credential.Version != spec.Credential.Version {
			if err := s.audit(ctx, tx, workspaceID, domain.AuditAccessCredentialRotated, "access-profile", string(id), map[string]string{
				"old_revision": fmt.Sprint(expected), "new_revision": fmt.Sprint(r.Revision), "secret_id": spec.Credential.ID,
				"old_version": fmt.Sprint(before.Spec.Credential.Version), "new_version": fmt.Sprint(spec.Credential.Version)}); err != nil {
				return nil, err
			}
		}
		return &r, nil
	})
}

func (s *Store) DisableAccessProfile(ctx context.Context, cmd resource.DisableAccessProfileCommand) (*resource.AccessProfileRevision, error) {
	workspaceID, id, expected, actor, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.ActorID, cmd.Now
	r, err := s.GetAccessProfileRevision(ctx, workspaceID, id, expected)
	if err != nil {
		return nil, err
	}
	if !r.Spec.Enabled {
		return r, nil
	}
	r.Spec.Enabled = false
	return s.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{
		WorkspaceID:      workspaceID,
		ID:               id,
		ExpectedRevision: expected,
		Spec:             r.Spec,
		ActorID:          actor,
		Now:              now,
	})
}

func (s *Store) ListHostsByAccessProfile(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) ([]resource.HostKey, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT workspace_id,id FROM managed_hosts WHERE workspace_id=? AND access_profile_id=? ORDER BY id`), workspaceID, string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []resource.HostKey{}
	for rows.Next() {
		var k resource.HostKey
		if err = rows.Scan(&k.WorkspaceID, &k.ID); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// isDefaultAccess reports whether new hosts of an environment get the entry.
func (s *Store) isDefaultAccess(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID) (bool, error) {
	var count int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM environments WHERE workspace_id=? AND access_profile_id=?`), workspaceID, string(id)).Scan(&count); err != nil {
		return false, fmt.Errorf("look for environments of Access Profile %s: %w", id, err)
	}
	return count > 0, nil
}

// staysDefault refuses a spec that no default may have, while the entry is one.
func (s *Store) staysDefault(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID, spec resource.AccessProfileSpec) error {
	if spec.MayBeDefault() {
		return nil
	}
	isDefault, err := s.isDefaultAccess(ctx, tx, workspaceID, id)
	if err == nil && isDefault {
		err = resource.ErrDefaultAccessNeedsKey
	}
	return err
}

func (s *Store) DeleteAccessProfile(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, actor int, now time.Time) error {
	_ = actor
	return s.inTx(ctx, "Access Profile deletion", func(ctx context.Context, tx *sql.Tx) error {
		// Lock the row first, so a Host being bound at this moment either commits
		// before the count or finds the profile deleted (120.7).
		lockQuery := `SELECT 1 FROM access_profiles WHERE workspace_id=? AND id=? AND deleted_at IS NULL`
		if s.dialect == sqldialect.PostgreSQL {
			lockQuery += ` FOR UPDATE`
		}
		var live int
		if err := tx.QueryRowContext(ctx, s.bind(lockQuery), workspaceID, string(id)).Scan(&live); errors.Is(err, sql.ErrNoRows) {
			return resource.ErrAccessProfileNotFound
		} else if err != nil {
			return fmt.Errorf("lock Access Profile %s: %w", id, err)
		}
		var refs int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM managed_hosts WHERE workspace_id=? AND access_profile_id=?`), workspaceID, string(id)).Scan(&refs); err != nil {
			return err
		}
		if refs > 0 {
			return resource.ErrConflict
		}
		if isDefault, err := s.isDefaultAccess(ctx, tx, workspaceID, id); err != nil {
			return err
		} else if isDefault {
			return resource.ErrDefaultAccessInUse
		}
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE access_profiles SET deleted_at=?,updated_at=? WHERE workspace_id=? AND id=? AND deleted_at IS NULL`), sqldialect.Time(now), sqldialect.Time(now), workspaceID, string(id))
		if err != nil {
			return err
		}
		if err := sqldialect.RowsAffected(res, resource.ErrAccessProfileNotFound); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, workspaceID, domain.AuditAccessProfileDeleted, "access-profile", string(id), map[string]string{"action": "tombstoned"}); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) accessProfileAuditAndEvent(ctx context.Context, tx *sql.Tx, workspace domain.WorkspaceID, p resource.AccessProfile, r resource.AccessProfileRevision, created bool) error {
	action := domain.AuditAccessProfileRevised
	if created {
		action = domain.AuditAccessProfileCreated
	}
	if err := s.audit(ctx, tx, workspace, action, "access-profile", string(p.ID), map[string]string{"revision": fmt.Sprint(r.Revision), "checksum": r.Checksum}); err != nil {
		return err
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"profileId": p.ID,
		"revision":  r.Revision,
	})
	if err != nil {
		return fmt.Errorf("marshal profile revision payload: %w", err)
	}
	now := sqldialect.Time(r.CreatedAt)
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_events(event_id,event_type,schema_version,occurred_at,producer,workspace_id,subject_kind,subject_id,subject_generation,subject_revision,correlation_id,causation_id,actor_user_id,actor_token_id,payload,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), string(id), eventing.AccessProfileChanged, 1, now, "machinarchy.access-profile", workspace, "access-profile", string(p.ID), r.Revision, r.Revision, "", "", r.CreatedBy, nil, string(payload), now)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_deliveries(event_id,consumer_group,attempts,available_at_ns) VALUES(?,?,0,?)`), string(id), eventing.ConsumerControlManager, r.CreatedAt.UTC().UnixNano())
	return err
}

func profileDocument(spec resource.AccessProfileSpec) (string, string, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(b)
	return string(b), hex.EncodeToString(sum[:]), nil
}

// validateHostAccessProfile checks that a live profile exists. Inside a
// transaction (lock true) it holds the profile row FOR SHARE on PostgreSQL, so
// DeleteAccessProfile, which takes the row FOR UPDATE, cannot tombstone the
// profile between this check and the Host that binds it (120.7).
func (s *Store) validateHostAccessProfile(ctx context.Context, q queryRower, workspaceID domain.WorkspaceID, id resource.ID, lock bool) error {
	var exists int
	query := `SELECT 1 FROM access_profiles WHERE workspace_id=? AND id=? AND deleted_at IS NULL`
	if lock && s.dialect == sqldialect.PostgreSQL {
		query += ` FOR SHARE`
	}
	err := q.QueryRowContext(ctx, s.bind(query), workspaceID, string(id)).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.ErrAccessProfileNotFound
	}
	return err
}

// SecretVersionPins names the Access Profile revisions that still pin ref:
// each live profile's current revision and the revision captured by every
// unfinished Operation target (ADR-064). Agent profiles hold no SecretRef.
func (s *Store) SecretVersionPins(ctx context.Context, ref secrets.Ref) ([]string, error) {
	pinned := func(document string) bool {
		var spec resource.AccessProfileSpec
		if json.Unmarshal([]byte(document), &spec) != nil {
			return true // unreadable documents fail closed
		}
		return spec.Credential.ID == ref.ID && spec.Credential.Version == ref.Version
	}
	var pins []string
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT p.id, r.revision, r.document FROM access_profiles p JOIN access_profile_revisions r ON r.profile_id=p.id AND r.revision=p.current_revision WHERE p.deleted_at IS NULL`))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, document string
		var revision uint64
		if err = rows.Scan(&id, &revision, &document); err != nil {
			_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
			return nil, err
		}
		if pinned(document) {
			pins = append(pins, fmt.Sprintf("access profile %s revision %d", id, revision))
		}
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT t.access_profile_id, t.access_profile_revision, r.document FROM operation_targets t JOIN access_profile_revisions r ON r.profile_id=t.access_profile_id AND r.revision=t.access_profile_revision WHERE t.state IN ('Pending','Running') AND t.access_profile_id <> ''`))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, document string
		var revision uint64
		if err = rows.Scan(&id, &revision, &document); err != nil {
			_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
			return nil, err
		}
		if pinned(document) {
			pins = append(pins, fmt.Sprintf("unfinished operation on access profile %s revision %d", id, revision))
		}
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	return pins, rows.Err()
}
