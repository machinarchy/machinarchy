package agents

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.SigningKeyStore = (*Store)(nil)

const signingKeyColumns = `id, state, public_key, secret_id, secret_version, origin, created_by, created_at_ns, activated_at_ns, retired_at_ns`

func scanSigningKey(row interface{ Scan(...any) error }) (resource.SigningKey, error) {
	var key resource.SigningKey
	var public string
	var created, activated, retired int64
	if err := row.Scan(&key.ID, &key.State, &public, &key.SecretID, &key.SecretVersion, &key.Origin, &key.CreatedBy,
		&created, &activated, &retired); err != nil {
		return key, err
	}
	raw, err := base64.StdEncoding.DecodeString(public)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return key, fmt.Errorf("stored signing key %s has an invalid public key", key.ID)
	}
	key.PublicKey = ed25519.PublicKey(raw)
	key.CreatedAt = time.Unix(0, created).UTC()
	if activated > 0 {
		t := time.Unix(0, activated).UTC()
		key.ActivatedAt = &t
	}
	if retired > 0 {
		t := time.Unix(0, retired).UTC()
		key.RetiredAt = &t
	}
	return key, nil
}

// ListSigningKeys implements resource.SigningKeyStore.
func (s *Store) ListSigningKeys(ctx context.Context) ([]resource.SigningKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+signingKeyColumns+` FROM agent_signing_keys ORDER BY created_at_ns DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list signing keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []resource.SigningKey
	for rows.Next() {
		key, err := scanSigningKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// CreateSigningKey implements resource.SigningKeyStore. The partial
// unique indexes refuse a second active or next key, also between replicas.
func (s *Store) CreateSigningKey(ctx context.Context, key resource.SigningKey, actor domain.Principal) error {
	if key.State != resource.SigningKeyActive && key.State != resource.SigningKeyNext {
		return fmt.Errorf("%w: a new signing key is active or next", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin signing key: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "signing key")
	var activated int64
	if key.State == resource.SigningKeyActive {
		activated = key.CreatedAt.UnixNano()
	}
	public := base64.StdEncoding.EncodeToString(key.PublicKey)
	if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO agent_signing_keys (id, state, public_key, secret_id, secret_version,
		origin, created_by, created_at_ns, activated_at_ns) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		key.ID, string(key.State), public, key.SecretID, key.SecretVersion, string(key.Origin), actor.UserID,
		key.CreatedAt.UnixNano(), activated); err != nil {
		if sqldialect.IsUniqueViolation(err) {
			if key.State == resource.SigningKeyNext {
				return resource.ErrSigningKeyStaged
			}
			return resource.ErrActiveSigningKeyExists
		}
		return fmt.Errorf("create signing key: %w", err)
	}
	if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: actor.UserID,
		Action: domain.AuditAgentSigningKeyCreated, TargetType: domain.AuditTargetSigningKey, TargetID: key.ID,
		Details: map[string]string{"state": string(key.State), "origin": string(key.Origin), "public_key": public}}); err != nil {
		return err
	}
	return tx.Commit()
}

// ActivateSigningKey implements resource.SigningKeyStore.
func (s *Store) ActivateSigningKey(ctx context.Context, actor domain.Principal, now time.Time) (resource.SigningKey, error) {
	return s.transition(ctx, actor, now, true)
}

// DiscardSigningKey implements resource.SigningKeyStore.
func (s *Store) DiscardSigningKey(ctx context.Context, actor domain.Principal, now time.Time) (resource.SigningKey, error) {
	return s.transition(ctx, actor, now, false)
}

// transition activates (retiring the active key) or discards the next key.
func (s *Store) transition(ctx context.Context, actor domain.Principal, now time.Time, activate bool) (resource.SigningKey, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return resource.SigningKey{}, fmt.Errorf("begin signing key change: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "signing key change")
	next, err := scanSigningKey(tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+signingKeyColumns+` FROM agent_signing_keys WHERE state = ?`),
		string(resource.SigningKeyNext)))
	if errors.Is(err, sql.ErrNoRows) {
		return resource.SigningKey{}, resource.ErrNoStagedSigningKey
	}
	if err != nil {
		return resource.SigningKey{}, fmt.Errorf("read next signing key: %w", err)
	}
	at := now.UnixNano()
	action := domain.AuditAgentSigningKeyDiscarded
	if activate {
		action = domain.AuditAgentSigningKeyActivated
		// Retire first: the unique index allows one active key.
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_signing_keys SET state = ?, retired_at_ns = ? WHERE state = ?`),
			string(resource.SigningKeyRetired), at, string(resource.SigningKeyActive)); err != nil {
			return resource.SigningKey{}, fmt.Errorf("retire active signing key: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_signing_keys SET state = ?, activated_at_ns = ? WHERE id = ? AND state = ?`),
			string(resource.SigningKeyActive), at, next.ID, string(resource.SigningKeyNext)); err != nil {
			return resource.SigningKey{}, fmt.Errorf("activate signing key: %w", err)
		}
		next.State = resource.SigningKeyActive
		t := now.UTC()
		next.ActivatedAt = &t
	} else {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_signing_keys SET state = ?, retired_at_ns = ? WHERE id = ? AND state = ?`),
			string(resource.SigningKeyRetired), at, next.ID, string(resource.SigningKeyNext)); err != nil {
			return resource.SigningKey{}, fmt.Errorf("discard signing key: %w", err)
		}
		next.State = resource.SigningKeyRetired
		t := now.UTC()
		next.RetiredAt = &t
	}
	if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: actor.UserID,
		Action: action, TargetType: domain.AuditTargetSigningKey, TargetID: next.ID,
		Details: map[string]string{"public_key": base64.StdEncoding.EncodeToString(next.PublicKey)}}); err != nil {
		return resource.SigningKey{}, err
	}
	if err := tx.Commit(); err != nil {
		return resource.SigningKey{}, fmt.Errorf("commit signing key change: %w", err)
	}
	return next, nil
}
