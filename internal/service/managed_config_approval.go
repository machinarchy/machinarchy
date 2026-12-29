package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Standing approval of enforcement (vision F2, ADR-078 §3). Where an apply
// needs approval under the policy, or a matched Host is in a protected
// environment, an enforce assignment acts as detect until an owner other than
// its last editor accepts it. The approval is bound to the assignment version,
// the revision's document hash and maxTargets; in protected environments it is
// bound to the exact Hosts that were shown. Any change needs a new approval.

// enforceNeed is what enforcement of an assignment needs now.
type enforceNeed struct {
	// approval is true where the policy holds a config.apply of maxTargets
	// Hosts, or a matched Host is in a protected environment.
	approval bool
	// protected are the matched Hosts in protected environments, sorted.
	protected []resource.ID
}

func (s *ConfigEnforcementService) enforceNeed(ctx context.Context, assignment *resource.ConfigAssignment) (enforceNeed, error) {
	var need enforceNeed
	set, err := s.targets.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if err != nil {
		return need, err
	}
	protectedEnvs := map[int]bool{}
	if s.environments != nil {
		list, err := s.environments.ListEnvironments(ctx, assignment.WorkspaceID)
		if err != nil {
			return need, err
		}
		for _, environment := range list {
			if environment.Protected {
				protectedEnvs[environment.ID] = true
			}
		}
	}
	for i := range set.Matched {
		if protectedEnvs[set.Matched[i].Metadata.EnvironmentID] {
			need.protected = append(need.protected, set.Matched[i].Metadata.ID)
		}
	}
	slices.Sort(need.protected)
	need.approval = s.enforceNeedsApproval(assignment.MaxTargets) || len(need.protected) > 0
	return need, nil
}

// standingApproval returns the approval that holds for the assignment as it is,
// or the reason enforcement waits. A reason of "" with a nil approval means no
// approval is needed.
func (s *ConfigEnforcementService) standingApproval(ctx context.Context, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	need enforceNeed) (*resource.ConfigStandingApproval, string, string, error) {
	if !need.approval {
		return nil, "", "", nil
	}
	approval, err := s.standing.GetConfigStandingApproval(ctx, assignment.WorkspaceID, assignment.ID)
	if errors.Is(err, resource.ErrConfigStandingApprovalNotFound) {
		return nil, resource.EnforcementAwaitingApproval, "an owner other than the last editor must approve enforcement (machinarchy assignments approve " + assignment.Name + "); acting as detect", nil
	}
	if err != nil {
		return nil, "", "", err
	}
	if !approval.Covers(assignment, parsed.SHA256) {
		return nil, resource.EnforcementApprovalOutdated, "the approval is for an earlier version, revision or maxTargets of the assignment; approve it again; acting as detect", nil
	}
	role, err := s.identities.GetWorkspaceRole(ctx, approval.ApprovedBy, assignment.WorkspaceID)
	if errors.Is(err, domain.ErrMembershipNotFound) || err == nil && !role.Allows(domain.PermissionRunsApprove) {
		return nil, resource.EnforcementApprovalOutdated, "the owner who approved enforcement can no longer approve; approve it again; acting as detect", nil
	}
	if err != nil {
		return nil, "", "", fmt.Errorf("read the approver's membership: %w", err)
	}
	return approval, "", "", nil
}

// ApproveConfigEnforcement accepts an enforce assignment as it is now, so that
// the Control Manager applies drift without holding each apply. It needs
// runs:approve (owners only) and refuses the person who last changed the
// assignment, except the only owner with a fresh code. expected is the assignment's resourceVersion the owner reviewed.
func (s *ConfigEnforcementService) ApproveConfigEnforcement(ctx context.Context, principal domain.Principal, ref string, expected uint64) (*resource.ConfigAssignment, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || principal.APITokenID != 0 || !principal.Role.Allows(domain.PermissionRunsApprove) {
		return nil, domain.ErrPermissionDenied
	}
	if s.configurations == nil || s.standing == nil || s.identities == nil {
		return nil, ErrNoEnforcement
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	if assignment.ResourceVersion != expected {
		return nil, resource.ErrConflict
	}
	if assignment.Mode != resource.ModeEnforce {
		return nil, fmt.Errorf("%w: only an assignment in enforce mode has enforcement to approve", domain.ErrInvalidInput)
	}
	note, err := s.approvers.mayRelease(ctx, principal, time.Now(), resource.ErrEnforceSelfApproval, assignment.UpdatedBy)
	if err != nil {
		return nil, err
	}
	parsed, err := s.reader.parsedRevision(ctx, principal.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	if len(parsed.SecretRefs) > 0 {
		return nil, fmt.Errorf("%w: a revision with secret references is not enforced yet", domain.ErrInvalidInput)
	}
	need, err := s.enforceNeed(ctx, assignment)
	if err != nil {
		return nil, err
	}
	if !need.approval {
		return nil, fmt.Errorf("%w: under the current policy enforcement needs no approval here", domain.ErrInvalidInput)
	}
	approval := &resource.ConfigStandingApproval{AssignmentID: assignment.ID, WorkspaceID: assignment.WorkspaceID, AssignmentVersion: assignment.ResourceVersion,
		DocumentSHA256: parsed.SHA256, MaxTargets: assignment.MaxTargets, ProtectedHosts: need.protected, ApprovedBy: principal.UserID, ApprovedAt: time.Now().UTC(), ConfirmedNote: note}
	if err := s.approvers.spendConfirmation(ctx, principal, note, new(bool)); err != nil {
		return nil, err
	}
	if err := s.standing.SaveConfigStandingApproval(ctx, approval); err != nil {
		return nil, err
	}
	return s.assignmentService.GetConfigAssignment(ctx, principal, string(assignment.ID))
}

// enforcementStatus says whether an enforce assignment acts now.
func (s *ConfigEnforcementService) enforcementStatus(ctx context.Context, assignment *resource.ConfigAssignment) (*resource.EnforcementStatus, error) {
	if assignment.Mode != resource.ModeEnforce || s.standing == nil || s.identities == nil {
		return nil, nil
	}
	parsed, err := s.reader.parsedRevision(ctx, assignment.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	if len(parsed.SecretRefs) > 0 {
		return &resource.EnforcementStatus{State: resource.EnforcementHeld, Message: "a revision with secret references is not enforced yet; acting as detect"}, nil
	}
	need, err := s.enforceNeed(ctx, assignment)
	if err != nil {
		return nil, err
	}
	approval, state, message, err := s.standingApproval(ctx, assignment, parsed, need)
	if err != nil {
		return nil, err
	}
	if state != "" {
		return &resource.EnforcementStatus{State: state, Message: message}, nil
	}
	if whole, _, err := s.activePauses(ctx, assignment, time.Now()); err != nil {
		return nil, err
	} else if whole != nil {
		return &resource.EnforcementStatus{State: resource.EnforcementPaused, Message: pauseText(whole) + "; acting as detect"}, nil
	}
	status := &resource.EnforcementStatus{State: resource.EnforcementActive}
	if approval != nil {
		if approval.ConfirmedNote != "" {
			status.ConfirmedBy, status.ConfirmedAt, status.ConfirmedNote = approval.ApprovedBy, &approval.ApprovedAt, approval.ConfirmedNote
		} else {
			status.ApprovedBy, status.ApprovedAt = approval.ApprovedBy, &approval.ApprovedAt
		}
	}
	return status, nil
}
