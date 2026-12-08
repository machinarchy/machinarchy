package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.TokenRejectionStore = (*Store)(nil)

// IdentifyRejectedAPIToken implements domain.TokenRejectionStore.
func (s *Store) IdentifyRejectedAPIToken(ctx context.Context, tokenHash string) (*domain.RejectedToken, error) {
	if len(tokenHash) != 64 {
		return nil, domain.ErrAPITokenNotFound
	}
	rejected := &domain.RejectedToken{Reason: domain.TokenRejectedAPIRefused}
	var expiresAt string
	var revokedAt sql.NullString
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT id, user_id, workspace_id, expires_at, revoked_at
		FROM api_tokens WHERE token_hash = ?`), tokenHash).
		Scan(&rejected.APITokenID, &rejected.UserID, &rejected.WorkspaceID, &expiresAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAPITokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("identify rejected API token: %w", err)
	}
	expiry, err := sqldialect.ParseTime(expiresAt)
	if err != nil {
		return nil, err
	}
	switch {
	case revokedAt.Valid:
		rejected.Reason = domain.TokenRejectedAPIRevoked
	case !expiry.After(time.Now()):
		rejected.Reason = domain.TokenRejectedAPIExpired
	}
	return rejected, nil
}

// RecordTokenRejection implements domain.TokenRejectionStore.
func (s *Store) RecordTokenRejection(ctx context.Context, rejected domain.RejectedToken) error {
	targetType, targetID := domain.AuditTargetUser, fmt.Sprint(rejected.UserID)
	details := map[string]string{"reason": rejected.Reason, "network": rejected.Network}
	if rejected.APITokenID > 0 {
		targetType, targetID = domain.AuditTargetAPIToken, fmt.Sprint(rejected.APITokenID)
		details["user"] = fmt.Sprint(rejected.UserID)
	}
	if rejected.Session != "" {
		details["session"] = rejected.Session
	}
	if rejected.Suppressed > 0 {
		details["suppressed"] = fmt.Sprint(rejected.Suppressed)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin token rejection audit: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "record token rejection")
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: rejected.WorkspaceID, Action: domain.AuditTokenRejected,
		TargetType: targetType, TargetID: targetID, Outcome: domain.AuditOutcomeDenied, Details: details}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit token rejection audit: %w", err)
	}
	return nil
}
