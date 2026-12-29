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

// GetConfigStandingApproval implements resource.ConfigStandingApprovalRepository.
func (s *Store) GetConfigStandingApproval(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID) (*resource.ConfigStandingApproval, error) {
	approval := &resource.ConfigStandingApproval{AssignmentID: assignmentID, WorkspaceID: workspaceID}
	var hosts, at string
	err := s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT assignment_version,document_sha256,max_targets,protected_hosts,approved_by,approved_at,confirmed_note
		FROM config_standing_approvals WHERE workspace_id=? AND assignment_id=?`), workspaceID, string(assignmentID)).
		Scan(&approval.AssignmentVersion, &approval.DocumentSHA256, &approval.MaxTargets, &hosts, &approval.ApprovedBy, &at, &approval.ConfirmedNote)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigStandingApprovalNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get config standing approval: %w", err)
	}
	if err := decodeJSON(hosts, &approval.ProtectedHosts); err != nil {
		return nil, err
	}
	if approval.ApprovedAt, err = sqldialect.ParseTime(at); err != nil {
		return nil, err
	}
	return approval, nil
}

// SaveConfigStandingApproval implements resource.ConfigStandingApprovalRepository.
func (s *Store) SaveConfigStandingApproval(ctx context.Context, approval *resource.ConfigStandingApproval) error {
	if err := approval.Validate(); err != nil {
		return err
	}
	hosts, err := encodeJSON(approval.ProtectedHosts)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "config standing approval save", func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.queryAssignments(ctx, tx, `workspace_id=? AND id=?`, approval.WorkspaceID, string(approval.AssignmentID))
		if err != nil {
			return err
		}
		if len(current) == 0 {
			return resource.ErrConfigAssignmentNotFound
		}
		if current[0].ResourceVersion != approval.AssignmentVersion || current[0].MaxTargets != approval.MaxTargets {
			return resource.ErrConflict
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_standing_approvals(assignment_id,workspace_id,assignment_version,document_sha256,max_targets,protected_hosts,approved_by,approved_at,confirmed_note)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(assignment_id) DO UPDATE SET assignment_version=excluded.assignment_version,
			document_sha256=excluded.document_sha256, max_targets=excluded.max_targets, protected_hosts=excluded.protected_hosts,
			approved_by=excluded.approved_by, approved_at=excluded.approved_at, confirmed_note=excluded.confirmed_note`),
			string(approval.AssignmentID), approval.WorkspaceID, approval.AssignmentVersion, approval.DocumentSHA256, approval.MaxTargets, hosts,
			approval.ApprovedBy, sqldialect.Time(approval.ApprovedAt), approval.ConfirmedNote); err != nil {
			return fmt.Errorf("save config standing approval: %w", err)
		}
		action, by := domain.AuditConfigAssignmentEnforcementApproved, "approved_by"
		if approval.ConfirmedNote != "" {
			if err := s.core.KeepOnlyOwner(ctx, tx, approval.WorkspaceID, approval.ApprovedBy, approval.ApprovedAt); err != nil {
				return err
			}
			action, by = domain.AuditConfigAssignmentEnforcementConfirmed, "confirmed_by"
		}
		details := map[string]string{"name": current[0].Name, "assignment_version": strconv.FormatUint(approval.AssignmentVersion, 10),
			"document_sha256": approval.DocumentSHA256, "max_targets": strconv.Itoa(approval.MaxTargets),
			"protected_hosts": strconv.Itoa(len(approval.ProtectedHosts)), by: strconv.Itoa(approval.ApprovedBy)}
		if approval.ConfirmedNote != "" {
			details["note"] = approval.ConfirmedNote
		}
		return s.audit(ctx, tx, approval.WorkspaceID, action, domain.AuditTargetAssignment, string(approval.AssignmentID), details)
	})
}
