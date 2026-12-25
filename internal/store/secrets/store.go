// Package secrets persists encrypted Secret Store records using the selected
// Machinarchy SQL database.
package secrets

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	domainsecrets "github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// maxNameBytes is the longest secret name; PostgreSQL stores VARCHAR(128).
const maxNameBytes = 128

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
		return nil, errors.New("secret store requires SQL database, supported dialect and audit appender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, dialect: d, logger: logger, appendAudit: appendAudit}, nil
}
func (s *Store) bind(q string) string { return s.dialect.Bind(q) }
func ts(t time.Time) string           { return sqldialect.Time(t) }

// audit appends to the chain of the default workspace, because runtime
// configuration and secrets are installation-wide (ADR-083). actor is kept only
// when ctx carries none. Details must never hold secret values, key material,
// secret names or change notes.
func (s *Store) audit(ctx context.Context, tx *sql.Tx, actor int, action, targetType, target string, details map[string]string) error {
	return s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: actor,
		Action: action, TargetType: targetType, TargetID: target, Details: details})
}

func versionDetails(version uint64) map[string]string {
	return map[string]string{"version": fmt.Sprint(version)}
}

func (s *Store) CreateSecret(ctx context.Context, m domainsecrets.Metadata, v domainsecrets.StoredVersion) error {
	if v.Ref.WorkspaceID <= 0 {
		return domainsecrets.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqldialect.Rollback(tx, s.logger, "create secret")
	if err = s.freeName(ctx, tx, v.Ref.WorkspaceID, m.Name); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO secret_metadata(id,workspace_id,name,description,purpose,current_version,created_at,updated_at,created_by) VALUES(?,?,?,?,?,?,?,?,?)`), m.ID, v.Ref.WorkspaceID, m.Name, m.Description, string(m.Purpose), m.CurrentVersion, ts(m.CreatedAt), ts(m.UpdatedAt), v.CreatedBy); err != nil {
		if sqldialect.IsUniqueViolation(err) { // another request took the name first
			return domainsecrets.ErrNameTaken
		}
		return err
	}
	if err = s.insertSecretVersion(ctx, tx, v); err != nil {
		return err
	}
	if err = s.audit(ctx, tx, v.CreatedBy, domain.AuditSecretCreated, domain.AuditTargetSecret, m.ID,
		map[string]string{"version": fmt.Sprint(v.Ref.Version), "purpose": string(m.Purpose)}); err != nil {
		return err
	}
	return tx.Commit()
}

// freeName makes name usable for a new secret of the workspace. Names are
// unique in the installation. A retired secret of the same workspace is
// renamed, never revived; any other holder keeps the name, and its ID is told
// only to its own workspace.
func (s *Store) freeName(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, name string) error {
	var id string
	var holder domain.WorkspaceID
	var retired sql.NullString
	err := tx.QueryRowContext(ctx, s.bind(`SELECT id,workspace_id,retired_at FROM secret_metadata WHERE name=?`), name).Scan(&id, &holder, &retired)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("look up secret name: %w", err)
	case holder != workspaceID:
		return domainsecrets.ErrNameTaken
	case !retired.Valid:
		return &domainsecrets.NameTakenError{ID: id}
	}
	suffix := " (retired " + id + ")"
	if keep := maxNameBytes - len(suffix); len(name) > keep {
		name = strings.ToValidUTF8(name[:max(keep, 0)], "")
	}
	if _, err = tx.ExecContext(ctx, s.bind(`UPDATE secret_metadata SET name=? WHERE id=?`), name+suffix, id); err != nil {
		return fmt.Errorf("rename retired secret: %w", err)
	}
	return nil
}

func (s *Store) AppendSecretVersion(ctx context.Context, id string, expected uint64, v domainsecrets.StoredVersion) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqldialect.Rollback(tx, s.logger, "append secret version")

	res, err := tx.ExecContext(ctx, s.bind(`UPDATE secret_metadata SET current_version=?,updated_at=? WHERE id=? AND workspace_id=? AND current_version=? AND retired_at IS NULL`), v.Ref.Version, ts(v.CreatedAt), id, v.Ref.WorkspaceID, expected)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("get sv affected rows: %w", err)
	}
	if n != 1 {
		return domainsecrets.ErrConflict
	}
	if err = s.insertSecretVersion(ctx, tx, v); err != nil {
		return err
	}
	if err = s.audit(ctx, tx, v.CreatedBy, domain.AuditSecretRotated, domain.AuditTargetSecret, id, versionDetails(v.Ref.Version)); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) insertSecretVersion(ctx context.Context, tx *sql.Tx, v domainsecrets.StoredVersion) error {
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO secret_versions(secret_id,workspace_id,version,key_id,data_aad_version,data_aad_key_id,wrapped_dek,ciphertext,created_at,created_by,public_key,fingerprint) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`), v.Ref.ID, v.Ref.WorkspaceID, v.Ref.Version, v.Ciphertext.KeyID, v.Ciphertext.AADVersion, v.Ciphertext.DataAADKeyID, v.Ciphertext.WrappedDEK, v.Ciphertext.Value, ts(v.CreatedAt), v.CreatedBy, v.PublicKey, v.Fingerprint)
	if err != nil || v.Fingerprint == "" {
		return err
	}
	// A generated key also leaves its own event (ADR-108 §4): the version and
	// the fingerprint, never the key.
	return s.audit(ctx, tx, v.CreatedBy, domain.AuditSecretKeyGenerated, domain.AuditTargetSecret, v.Ref.ID,
		map[string]string{"version": fmt.Sprint(v.Ref.Version), "fingerprint": v.Fingerprint})
}
func (s *Store) GetSecret(ctx context.Context, workspaceID domain.WorkspaceID, id string) (domainsecrets.Metadata, error) {
	var m domainsecrets.Metadata
	var created, updated string
	var retired sql.NullString
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT id,name,description,purpose,current_version,created_at,updated_at,retired_at FROM secret_metadata WHERE id=? AND workspace_id=?`), id, workspaceID).Scan(&m.ID, &m.Name, &m.Description, &m.Purpose, &m.CurrentVersion, &created, &updated, &retired)
	if errors.Is(err, sql.ErrNoRows) {
		return m, domainsecrets.ErrNotFound
	}
	if err != nil {
		return m, err
	}
	if err = metadataTimes(&m, created, updated, retired); err != nil {
		return m, err
	}
	return m, nil
}

// ListSecrets implements secrets.Repository.
func (s *Store) ListSecrets(ctx context.Context, workspaceID domain.WorkspaceID, after string, limit int) ([]domainsecrets.Metadata, string, error) {
	if limit < 1 || limit > domainsecrets.MaxListLimit {
		return nil, "", domainsecrets.ErrInvalid
	}
	query, args := `SELECT id,name,description,purpose,current_version,created_at,updated_at,retired_at FROM secret_metadata WHERE workspace_id=?`, []any{workspaceID}
	if after != "" {
		// An unknown cursor would otherwise look like the end of the list.
		var name string
		err := s.db.QueryRowContext(ctx, s.bind(`SELECT name FROM secret_metadata WHERE id=? AND workspace_id=?`), after, workspaceID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", domainsecrets.ErrInvalid
		}
		if err != nil {
			return nil, "", fmt.Errorf("read secret cursor: %w", err)
		}
		query, args = query+` AND name>?`, append(args, name)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+` ORDER BY name LIMIT ?`), append(args, limit+1)...)
	if err != nil {
		return nil, "", err
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query list secrets") }()
	out := []domainsecrets.Metadata{}
	for rows.Next() {
		var m domainsecrets.Metadata
		var created, updated string
		var retired sql.NullString
		if err = rows.Scan(&m.ID, &m.Name, &m.Description, &m.Purpose, &m.CurrentVersion, &created, &updated, &retired); err != nil {
			return nil, "", err
		}
		if err = metadataTimes(&m, created, updated, retired); err != nil {
			return nil, "", err
		}
		out = append(out, m)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if len(out) > limit {
		return out[:limit], out[limit-1].ID, nil
	}
	return out, "", nil
}
func (s *Store) GetSecretVersion(ctx context.Context, ref domainsecrets.Ref) (domainsecrets.StoredVersion, error) {
	var v domainsecrets.StoredVersion
	var created string
	var retired sql.NullString
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT v.secret_id,v.version,v.created_at,v.created_by,v.retired_at,v.key_id,v.data_aad_version,v.data_aad_key_id,v.wrapped_dek,v.ciphertext FROM secret_versions v JOIN secret_metadata m ON m.id=v.secret_id WHERE v.secret_id=? AND v.version=? AND v.workspace_id=? AND m.workspace_id=? AND m.retired_at IS NULL AND v.retired_at IS NULL`), ref.ID, ref.Version, ref.WorkspaceID, ref.WorkspaceID).Scan(&v.Ref.ID, &v.Ref.Version, &created, &v.CreatedBy, &retired, &v.Ciphertext.KeyID, &v.Ciphertext.AADVersion, &v.Ciphertext.DataAADKeyID, &v.Ciphertext.WrappedDEK, &v.Ciphertext.Value)
	if errors.Is(err, sql.ErrNoRows) {
		return v, domainsecrets.ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if v.CreatedAt, v.RetiredAt, err = versionTimes(created, retired); err != nil {
		return v, err
	}
	v.Ref.WorkspaceID = ref.WorkspaceID
	return v, nil
}
func (s *Store) ListSecretVersions(ctx context.Context, workspaceID domain.WorkspaceID, id string) ([]domainsecrets.Version, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT version,created_at,created_by,retired_at,public_key,fingerprint FROM secret_versions WHERE secret_id=? AND workspace_id=? ORDER BY version DESC`), id, workspaceID)
	if err != nil {
		return nil, err
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query list secret versions") }()

	out := []domainsecrets.Version{}
	for rows.Next() {
		var v domainsecrets.Version
		var created string
		var retired sql.NullString
		v.Ref.ID, v.Ref.WorkspaceID = id, workspaceID
		if err = rows.Scan(&v.Ref.Version, &created, &v.CreatedBy, &retired, &v.PublicKey, &v.Fingerprint); err != nil {
			return nil, err
		}
		if v.CreatedAt, v.RetiredAt, err = versionTimes(created, retired); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// RetireSecretVersion retires one version that is not the secret's current one.
func (s *Store) RetireSecretVersion(ctx context.Context, ref domainsecrets.Ref, actor int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqldialect.Rollback(tx, s.logger, "retire secret version")
	res, err := tx.ExecContext(ctx, s.bind(`UPDATE secret_versions SET retired_at=? WHERE secret_id=? AND version=? AND workspace_id=? AND retired_at IS NULL AND version <> (SELECT current_version FROM secret_metadata WHERE id=?)`), ts(time.Now()), ref.ID, ref.Version, ref.WorkspaceID, ref.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rs affected rows: %w", err)
	}
	if n != 1 {
		return domainsecrets.ErrNotFound
	}
	if err = s.audit(ctx, tx, actor, domain.AuditSecretVersionRetired, domain.AuditTargetSecret, ref.ID, versionDetails(ref.Version)); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) RetireSecret(ctx context.Context, workspaceID domain.WorkspaceID, id string, actor int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqldialect.Rollback(tx, s.logger, "retire secret")
	now := ts(time.Now())
	res, err := tx.ExecContext(ctx, s.bind(`UPDATE secret_metadata SET retired_at=?,updated_at=? WHERE id=? AND workspace_id=? AND retired_at IS NULL`), now, now, id, workspaceID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("get rs affected rows: %w", err)
	}
	if n != 1 {
		return domainsecrets.ErrNotFound
	}
	if err = s.audit(ctx, tx, actor, domain.AuditSecretRetired, domain.AuditTargetSecret, id, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListRewrapCandidates(ctx context.Context, keyID string, limit int) ([]domainsecrets.RewrapCandidate, error) {
	if strings.TrimSpace(keyID) == "" || limit < 1 || limit > 256 {
		return nil, errors.New("secret rewrap query requires a key ID and batch size from 1 to 256")
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT v.secret_id,v.version,v.workspace_id,m.purpose,v.key_id,v.data_aad_version,v.data_aad_key_id,v.wrapped_dek,v.ciphertext
		FROM secret_versions v JOIN secret_metadata m ON m.id=v.secret_id
		WHERE v.key_id=? ORDER BY v.secret_id,v.version LIMIT ?`), keyID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query secret DEK rewrap batch") }()
	candidates := make([]domainsecrets.RewrapCandidate, 0, limit)
	for rows.Next() {
		var candidate domainsecrets.RewrapCandidate
		if err = rows.Scan(&candidate.Ref.ID, &candidate.Ref.Version, &candidate.Ref.WorkspaceID, &candidate.Purpose,
			&candidate.Ciphertext.KeyID, &candidate.Ciphertext.AADVersion, &candidate.Ciphertext.DataAADKeyID, &candidate.Ciphertext.WrappedDEK, &candidate.Ciphertext.Value); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

// RewrapSecretVersion replaces the whole envelope in one statement, so the
// wrapped key, the value and their AAD version never disagree.
func (s *Store) RewrapSecretVersion(ctx context.Context, r domainsecrets.Rewrap, actor int) error {
	ref, next := r.Ref, r.Ciphertext
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqldialect.Rollback(tx, s.logger, "rewrap secret DEK")
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE secret_versions SET key_id=?,wrapped_dek=?,ciphertext=?,data_aad_version=?,data_aad_key_id=?
		WHERE secret_id=? AND version=? AND workspace_id=? AND key_id=?`), next.KeyID, next.WrappedDEK, next.Value, next.AADVersion, next.DataAADKeyID,
		ref.ID, ref.Version, ref.WorkspaceID, r.OldKeyID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read rewrapped secret version count: %w", err)
	}
	if affected != 1 {
		return domainsecrets.ErrConflict
	}
	if err = s.audit(ctx, tx, actor, domain.AuditSecretDEKRewrapped, domain.AuditTargetSecret, ref.ID, map[string]string{
		"version": fmt.Sprint(ref.Version), "old_key_id": r.OldKeyID, "new_key_id": next.KeyID,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CountVersionsByKey(ctx context.Context, keyID string) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM secret_versions WHERE key_id=?`), keyID).Scan(&count)
	return count, err
}

// stamped reads a stored time; a damaged one is an error, never year 1.
func stamped(text string) (time.Time, error) { return sqldialect.ParseTime(text) }

func metadataTimes(m *domainsecrets.Metadata, created, updated string, retired sql.NullString) (err error) {
	if m.CreatedAt, err = stamped(created); err != nil {
		return err
	}
	if m.UpdatedAt, err = stamped(updated); err != nil {
		return err
	}
	m.RetiredAt, err = sqldialect.ParseNullTime(retired)
	return err
}

func versionTimes(created string, retired sql.NullString) (createdAt time.Time, retiredAt *time.Time, err error) {
	if createdAt, err = stamped(created); err != nil {
		return time.Time{}, nil, err
	}
	retiredAt, err = sqldialect.ParseNullTime(retired)
	return createdAt, retiredAt, err
}
