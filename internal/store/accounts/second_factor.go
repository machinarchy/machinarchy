package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.SecondFactorStore = (*Store)(nil)

var errNoCipher = errors.New("second factor keys cannot be sealed: the account store has no cipher")

func secondFactorAAD(column string, workspaceID domain.WorkspaceID, userID int) string {
	return core.DataAAD(column, workspaceID, strconv.Itoa(userID), "")
}

// secondFactorRow is what deciding about a code needs.
type secondFactorRow struct {
	workspaceID domain.WorkspaceID
	sealed      string
	lastStep    int64
	wrong       int
	wrongSince  int64
	createdAt   string
}

// stoppedUntil is when codes work again, or zero when they work at now.
func (r secondFactorRow) stoppedUntil(now time.Time) time.Time {
	until := time.Unix(0, r.wrongSince).Add(domain.WrongCodeWindow).UTC()
	if r.wrong < domain.MaxWrongCodes || !now.Before(until) {
		return time.Time{}
	}
	return until
}

// readSecondFactor returns the account's row, or domain.ErrNoSecondFactor. In a
// transaction that changes it, lock makes others wait; SQLite has one
// connection.
func (s *Store) readSecondFactor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID int, lock bool) (secondFactorRow, error) {
	query := `SELECT workspace_id, key_sealed, last_step, wrong_codes, wrong_since_ns, created_at FROM second_factors WHERE user_id = ?`
	if lock && s.dialect == sqldialect.PostgreSQL {
		query += ` FOR UPDATE`
	}
	var row secondFactorRow
	err := q.QueryRowContext(ctx, s.bind(query), userID).Scan(&row.workspaceID, &row.sealed, &row.lastStep, &row.wrong, &row.wrongSince, &row.createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return row, domain.ErrNoSecondFactor
	}
	if err != nil {
		return row, fmt.Errorf("read second factor: %w", err)
	}
	return row, nil
}

func (s *Store) countRecoveryCodes(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID int) (int, error) {
	var left int
	if err := q.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM second_factor_recovery_codes WHERE user_id = ?`), userID).Scan(&left); err != nil {
		return 0, fmt.Errorf("count recovery codes: %w", err)
	}
	return left, nil
}

// GetSecondFactor implements domain.SecondFactorStore.
func (s *Store) GetSecondFactor(ctx context.Context, userID int, now time.Time) (domain.SecondFactorState, error) {
	row, err := s.readSecondFactor(ctx, s.db, userID, false)
	if errors.Is(err, domain.ErrNoSecondFactor) {
		return domain.SecondFactorState{}, nil
	}
	if err != nil {
		return domain.SecondFactorState{}, err
	}
	since, err := sqldialect.ParseTime(row.createdAt)
	if err != nil {
		return domain.SecondFactorState{}, err
	}
	left, err := s.countRecoveryCodes(ctx, s.db, userID)
	if err != nil {
		return domain.SecondFactorState{}, err
	}
	state := domain.SecondFactorState{Enabled: true, Since: &since, RecoveryCodesLeft: left}
	if until := row.stoppedUntil(now); !until.IsZero() {
		state.CodesStoppedUntil = &until
	}
	return state, nil
}

// StartSecondFactor implements domain.SecondFactorStore.
func (s *Store) StartSecondFactor(ctx context.Context, pending domain.PendingSecondFactor, now time.Time) error {
	if s.cipher == nil {
		return errNoCipher
	}
	if pending.UserID <= 0 || pending.WorkspaceID <= 0 || !domain.ValidSessionID(pending.SessionID) || len(pending.Key) == 0 {
		return fmt.Errorf("%w: a second factor needs an account, a session and a key", domain.ErrInvalidInput)
	}
	sealed, err := s.cipher.Seal(ctx, pending.Key, secondFactorAAD(core.ColumnSecondFactorSetup, pending.WorkspaceID, pending.UserID))
	if err != nil {
		return fmt.Errorf("seal second factor key: %w", err)
	}
	// Keys nobody finished with do not stay.
	if _, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM second_factor_setups WHERE expires_at_ns <= ?`), now.UnixNano()); err != nil {
		return fmt.Errorf("drop expired second factor setups: %w", err)
	}
	replaces := 0
	if pending.Replaces {
		replaces = 1
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO second_factor_setups (user_id, workspace_id, session_id, key_sealed, replaces, expires_at_ns)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET workspace_id = excluded.workspace_id, session_id = excluded.session_id,
			key_sealed = excluded.key_sealed, replaces = excluded.replaces, expires_at_ns = excluded.expires_at_ns`),
		pending.UserID, pending.WorkspaceID, pending.SessionID, sealed, replaces, pending.ExpiresAt.UnixNano()); err != nil {
		return fmt.Errorf("store second factor setup: %w", err)
	}
	return nil
}

// takeSetup deletes the setup that waits for sessionID and returns it with its
// key opened. The caller's transaction brings it back when the code is wrong.
func (s *Store) takeSetup(ctx context.Context, tx *sql.Tx, userID int, sessionID string, now time.Time) (domain.PendingSecondFactor, error) {
	pending := domain.PendingSecondFactor{UserID: userID, SessionID: sessionID}
	var sealed string
	var replaces int
	err := tx.QueryRowContext(ctx, s.bind(`DELETE FROM second_factor_setups WHERE user_id = ? AND session_id = ? AND expires_at_ns > ?
		RETURNING workspace_id, key_sealed, replaces`), userID, sessionID, now.UnixNano()).Scan(&pending.WorkspaceID, &sealed, &replaces)
	if errors.Is(err, sql.ErrNoRows) {
		return pending, domain.ErrSecondFactorSetupExpired
	}
	if err != nil {
		return pending, fmt.Errorf("take second factor setup: %w", err)
	}
	pending.Replaces = replaces == 1
	pending.Key, err = s.cipher.Open(ctx, sealed, secondFactorAAD(core.ColumnSecondFactorSetup, pending.WorkspaceID, userID))
	if err != nil {
		return pending, fmt.Errorf("open second factor key: %w", err)
	}
	return pending, nil
}

// ConfirmSecondFactor implements domain.SecondFactorStore.
func (s *Store) ConfirmSecondFactor(ctx context.Context, userID int, sessionID, code string, recoveryHashes []string, now time.Time) error {
	if s.cipher == nil {
		return errNoCipher
	}
	if len(recoveryHashes) == 0 {
		return fmt.Errorf("%w: a second factor needs recovery codes", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin second factor setup: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "second factor setup")
	pending, err := s.takeSetup(ctx, tx, userID, sessionID, now)
	if err != nil {
		return err
	}
	defer core.Wipe(pending.Key)
	step, ok := domain.MatchTOTP(pending.Key, code, now)
	if !ok {
		return domain.ErrWrongCode
	}
	_, err = s.readSecondFactor(ctx, tx, userID, true)
	replaced := err == nil
	if err != nil && !errors.Is(err, domain.ErrNoSecondFactor) {
		return err
	}
	// One was set up since this setup began, and nothing of it was asked for.
	if replaced && !pending.Replaces {
		return domain.ErrSecondFactorSetupExpired
	}
	if err := s.insertSecondFactor(ctx, tx, pending, step, recoveryHashes, now); err != nil {
		return err
	}
	ended, _, err := s.revokeAll(ctx, tx, userID, sessionID, domain.SessionRevokedSecondFactor, now)
	if err != nil {
		return err
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: pending.WorkspaceID, Action: domain.AuditSecondFactorSet,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(userID),
		Details: map[string]string{"replaced": strconv.FormatBool(replaced), "sessions_revoked": fmt.Sprint(ended)}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit second factor setup: %w", err)
	}
	return nil
}

// insertSecondFactor stores pending as the account's second factor, in place of
// an earlier one. step is that of its first code, which is used with it.
func (s *Store) insertSecondFactor(ctx context.Context, tx *sql.Tx, pending domain.PendingSecondFactor, step int64, recoveryHashes []string, now time.Time) error {
	if err := s.deleteSecondFactor(ctx, tx, pending.UserID); err != nil {
		return err
	}
	sealed, err := s.cipher.Seal(ctx, pending.Key, secondFactorAAD(core.ColumnSecondFactor, pending.WorkspaceID, pending.UserID))
	if err != nil {
		return fmt.Errorf("seal second factor key: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO second_factors (user_id, workspace_id, key_sealed, last_step, created_at) VALUES (?, ?, ?, ?, ?)`),
		pending.UserID, pending.WorkspaceID, sealed, step, sqldialect.Time(now)); err != nil {
		return fmt.Errorf("store second factor: %w", err)
	}
	for _, hash := range recoveryHashes {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO second_factor_recovery_codes (user_id, code_hash) VALUES (?, ?)`), pending.UserID, hash); err != nil {
			return fmt.Errorf("store recovery code: %w", err)
		}
	}
	return nil
}

// UseCode implements domain.SecondFactorStore. The row is locked from the first
// read, so codes sent at once are decided one after another.
func (s *Store) UseCode(ctx context.Context, userID int, code string, now time.Time) (bool, error) {
	if s.cipher == nil {
		return false, errNoCipher
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin second factor code: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "second factor code")
	row, err := s.readSecondFactor(ctx, tx, userID, true)
	if err != nil {
		return false, err
	}
	if until := row.stoppedUntil(now); !until.IsZero() {
		return false, &domain.CodesStoppedError{RetryAfter: until.Sub(now)}
	}
	key, err := s.cipher.Open(ctx, row.sealed, secondFactorAAD(core.ColumnSecondFactor, row.workspaceID, userID))
	if err != nil {
		return false, fmt.Errorf("open second factor key: %w", err)
	}
	defer core.Wipe(key)
	step, ok := domain.MatchTOTP(key, code, now)
	if !ok || step <= row.lastStep {
		stopped, err := s.countWrongCode(ctx, tx, userID, row, now)
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("commit wrong code: %w", err)
		}
		return stopped, domain.ErrWrongCode
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE second_factors SET last_step = ? WHERE user_id = ?`), step, userID); err != nil {
		return false, fmt.Errorf("spend code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit code: %w", err)
	}
	return false, nil
}

// countWrongCode adds one to the wrong codes of the window and reports whether
// this one stops codes. A right code does not clear the count: it would give a
// guesser more tries.
func (s *Store) countWrongCode(ctx context.Context, tx *sql.Tx, userID int, row secondFactorRow, now time.Time) (bool, error) {
	if row.wrong == 0 || !now.Before(time.Unix(0, row.wrongSince).Add(domain.WrongCodeWindow)) {
		row.wrong, row.wrongSince = 0, now.UnixNano()
	}
	row.wrong++
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE second_factors SET wrong_codes = ?, wrong_since_ns = ? WHERE user_id = ?`),
		row.wrong, row.wrongSince, userID); err != nil {
		return false, fmt.Errorf("count wrong code: %w", err)
	}
	until := row.stoppedUntil(now)
	if until.IsZero() {
		return false, nil
	}
	return true, s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: row.workspaceID, Action: domain.AuditCodesStopped,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(userID), Outcome: domain.AuditOutcomeDenied,
		Details: map[string]string{"wrong_codes": fmt.Sprint(row.wrong), "until": until.Format(time.RFC3339)}})
}

// UseRecoveryCode implements domain.SecondFactorStore. The delete decides, so
// a code sent twice at once works once.
func (s *Store) UseRecoveryCode(ctx context.Context, userID int, hash string, use domain.SecondFactorUse, _ time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin recovery code: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "recovery code")
	row, err := s.readSecondFactor(ctx, tx, userID, true)
	if err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM second_factor_recovery_codes WHERE user_id = ? AND code_hash = ?`), userID, hash)
	if err != nil {
		return 0, fmt.Errorf("spend recovery code: %w", err)
	}
	if err := sqldialect.RowsAffected(result, domain.ErrWrongCode); err != nil {
		return 0, err
	}
	left, err := s.countRecoveryCodes(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: row.workspaceID, Action: domain.AuditRecoveryCodeUsed,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(userID),
		Details: map[string]string{"used_for": string(use), "left": fmt.Sprint(left)}}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit recovery code: %w", err)
	}
	return left, nil
}

// RemoveSecondFactor implements domain.SecondFactorStore.
func (s *Store) RemoveSecondFactor(ctx context.Context, removal domain.SecondFactorRemoval, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin second factor removal: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "second factor removal")
	row, err := s.readSecondFactor(ctx, tx, removal.UserID, true)
	if err != nil {
		return err
	}
	if row.workspaceID != removal.WorkspaceID {
		return domain.ErrNoSecondFactor
	}
	if err := s.dropSecondFactor(ctx, tx, removal.UserID); err != nil {
		return err
	}
	ended := 0
	if removal.EndSessions {
		if ended, _, err = s.revokeAll(ctx, tx, removal.UserID, "", domain.SessionRevokedSecondFactor, now); err != nil {
			return err
		}
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: row.workspaceID, Action: domain.AuditSecondFactorRemoved,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(removal.UserID),
		Details: map[string]string{"by": removal.By, "sessions_revoked": fmt.Sprint(ended)}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit second factor removal: %w", err)
	}
	return nil
}

// dropSecondFactor deletes in tx all there is of the account's second factor,
// also a setup that waits.
func (s *Store) dropSecondFactor(ctx context.Context, tx *sql.Tx, userID int) error {
	if err := s.deleteSecondFactor(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM second_factor_setups WHERE user_id = ?`), userID); err != nil {
		return fmt.Errorf("delete second factor setup: %w", err)
	}
	return nil
}

// deleteSecondFactor deletes the key and, through the foreign key, the recovery
// codes.
func (s *Store) deleteSecondFactor(ctx context.Context, tx *sql.Tx, userID int) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM second_factors WHERE user_id = ?`), userID); err != nil {
		return fmt.Errorf("delete second factor: %w", err)
	}
	return nil
}
