package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// consumedEnrollment is what a registration's enrolment allows.
type consumedEnrollment struct {
	details map[string]string
	tokenID string
	hostID  string // bind the agent to this managed host ("" for none)
	// workspaceID is the host's.
	workspaceID domain.WorkspaceID
	// bound: the agent is bound to hostID already, and stays so.
	bound bool
}

// consumeEnrollment checks the registration's enrolment and, for a per-host
// token, marks it used. When no such token has the hash, a join token may let
// the agent in. It returns audit details naming how the agent enrolled. The
// UPDATE re-checks used_at, so two registrations racing for one token cannot
// both succeed. boundHostID is the host the agent has already, if any.
func (s *Store) consumeEnrollment(ctx context.Context, tx *sql.Tx, enrollment resource.Enrollment, requestID, agentID, boundHostID string, now time.Time) (consumedEnrollment, error) {
	if enrollment.Shared {
		return consumedEnrollment{details: map[string]string{"enrollment": "shared_token"}}, nil
	}
	if enrollment.TokenHash == "" {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	token, err := scanToken(tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+enrollmentColumns+` FROM agent_enrollment_tokens
		WHERE token_hash = ? AND workspace_id = ?`), enrollment.TokenHash, domain.DefaultWorkspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return s.joinWithToken(ctx, tx, enrollment, agentID, boundHostID)
	}
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("read enrollment token: %w", err)
	}
	if !token.Usable(now) || !token.Matches(enrollment.Hostname) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_enrollment_tokens SET used_at = ?, used_request_id = ?, used_by_agent = ?
		WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`), sqldialect.Time(now), requestID, agentID, token.ID)
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("consume enrollment token: %w", err)
	}
	if err := sqldialect.RowsAffected(result, resource.ErrEnrollmentRejected); err != nil {
		return consumedEnrollment{}, err
	}
	details := map[string]string{"enrollment": "token", "token_id": token.ID}
	if token.HostID != "" {
		details["host_id"] = token.HostID
	}
	return s.keepHost(ctx, tx, consumedEnrollment{details: details, tokenID: token.ID, hostID: token.HostID})
}

// joinWithToken lets the agent in with a join token, which makes its host in
// this transaction.
func (s *Store) joinWithToken(ctx context.Context, tx *sql.Tx, enrollment resource.Enrollment, agentID, boundHostID string) (consumedEnrollment, error) {
	if enrollment.Join == nil {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	joined, err := enrollment.Join(ctx, agentID, boundHostID)
	if errors.Is(err, resource.ErrJoinRejected) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	if err != nil {
		return consumedEnrollment{}, err
	}
	hostID := string(joined.HostID)
	return s.keepHost(ctx, tx, consumedEnrollment{tokenID: joined.TokenID, hostID: hostID, bound: hostID == boundHostID,
		details: map[string]string{"enrollment": "join_token", "token_id": joined.TokenID, "token_name": joined.TokenName, "host_id": hostID}})
}

// keepHost makes sure that the host of consumed, if it has one, is there until
// the transaction ends.
func (s *Store) keepHost(ctx context.Context, tx *sql.Tx, consumed consumedEnrollment) (consumedEnrollment, error) {
	if consumed.hostID == "" {
		return consumed, nil
	}
	// The Host is kept before the agent and its binding are written: a deletion
	// holds the Host and then takes its binding.
	query := `SELECT workspace_id FROM managed_hosts WHERE id = ?`
	if s.dialect == sqldialect.PostgreSQL {
		query += ` FOR KEY SHARE`
	}
	err := tx.QueryRowContext(ctx, s.dialect.Bind(query), consumed.hostID).Scan(&consumed.workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected // the host was deleted after the token was issued
	}
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("read host to bind: %w", err)
	}
	return consumed, nil
}
