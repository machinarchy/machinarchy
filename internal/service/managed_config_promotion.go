package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Promotion and rollback (ADR-094 §5): one change of an assignment's revision,
// with the permissions, confirmations and approval rules of an update, followed
// by a plan. Nothing is applied.

// ConfigMoveRequest is what a promotion and a rollback share.
type ConfigMoveRequest struct {
	ExpectedResourceVersion uint64
	// ExpectTargetsHash and ConfirmEnvironment are those of an update: the
	// confirmation replaces the stored one.
	ExpectTargetsHash  string
	ConfirmEnvironment domain.ConfirmEnvironment
}

// ConfigMove is a moved assignment and its plan.
type ConfigMove struct {
	Assignment *resource.ConfigAssignment
	// Plan is nil when PlanError says why none was created. The move stands.
	Plan      *ConfigPlanView
	PlanError error
}

// PromoteConfigAssignment moves the assignment to the revision the assignment
// from, by ID or name, pins now.
func (s *ConfigAssignmentService) PromoteConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID,
	from string, request ConfigMoveRequest) (*ConfigMove, error) {
	assignment, err := s.movableAssignment(ctx, principal, id, request.ExpectedResourceVersion)
	if err != nil {
		return nil, err
	}
	if from == "" {
		return nil, fmt.Errorf("%w: name the assignment to promote from", domain.ErrInvalidInput)
	}
	source, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, from)
	if err != nil {
		return nil, err
	}
	if source.ConfigurationID != assignment.ConfigurationID {
		return nil, fmt.Errorf("%w: the two assignments use different configurations", domain.ErrInvalidInput)
	}
	return s.moveAssignment(ctx, principal, assignment, source.Revision, request,
		resource.ConfigAssignmentMove{SourceID: source.ID, SourceVersion: source.ResourceVersion})
}

// RollbackConfigAssignment moves the assignment to an earlier revision, named
// by number or, when digest is set, by document digest.
func (s *ConfigAssignmentService) RollbackConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID,
	number uint64, digest string, request ConfigMoveRequest) (*ConfigMove, error) {
	assignment, err := s.movableAssignment(ctx, principal, id, request.ExpectedResourceVersion)
	if err != nil {
		return nil, err
	}
	if digest != "" {
		revision, err := s.configurationService.GetConfigurationRevisionByDigest(ctx, principal, string(assignment.ConfigurationID), digest)
		if err != nil {
			return nil, err
		}
		number = revision.Number
	}
	switch {
	case number == 0:
		return nil, fmt.Errorf("%w: name the revision to roll back to", domain.ErrInvalidInput)
	case number > assignment.Revision:
		return nil, fmt.Errorf("%w: revision %d is later than the pinned revision %d, so it is not a rollback", domain.ErrInvalidInput, number, assignment.Revision)
	}
	return s.moveAssignment(ctx, principal, assignment, number, request, resource.ConfigAssignmentMove{})
}

func (s *ConfigAssignmentService) movableAssignment(ctx context.Context, principal domain.Principal, id resource.ID,
	expected uint64) (*resource.ConfigAssignment, error) {
	if err := s.reader.authorizeAssignmentSave(principal); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if assignment.ResourceVersion != expected {
		return nil, resource.ErrConflict
	}
	return assignment, nil
}

func (s *ConfigAssignmentService) moveAssignment(ctx context.Context, principal domain.Principal, assignment *resource.ConfigAssignment,
	number uint64, request ConfigMoveRequest, move resource.ConfigAssignmentMove) (*ConfigMove, error) {
	if number == assignment.Revision {
		return nil, fmt.Errorf("%w: the assignment already pins revision %d", domain.ErrInvalidInput, number)
	}
	spec := assignment.ConfigAssignmentSpec
	spec.Revision, spec.ConfirmEnvironment = number, request.ConfirmEnvironment
	if err := s.checkEnforceMode(spec); err != nil {
		return nil, err
	}
	replacesSecrets, err := s.reader.hasSecrets(ctx, principal.WorkspaceID, assignment.ConfigurationID, assignment.Revision)
	if err != nil {
		return nil, err
	}
	accepted, err := s.checkAssignment(ctx, principal, spec, replacesSecrets, request.ExpectTargetsHash)
	if err != nil {
		return nil, err
	}
	revision, err := s.configurations.GetConfigurationRevision(ctx, principal.WorkspaceID, spec.ConfigurationID, number)
	if err != nil {
		return nil, err
	}
	move.FromRevision, move.SHA256 = assignment.Revision, revision.SHA256
	assignment.ConfigAssignmentSpec, assignment.AcceptedHosts = spec, accepted
	assignment.UpdatedAt, assignment.UpdatedBy, assignment.UpdatedByTokenID = time.Now().UTC(), principal.UserID, principal.APITokenID
	if err := s.configurations.MoveConfigAssignment(ctx, assignment, request.ExpectedResourceVersion, move); err != nil {
		return nil, err
	}
	moved := &ConfigMove{Assignment: assignment}
	// A host may have joined since the check above.
	plan, err := s.planService.planAssignment(ctx, assignment, resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID},
		s.planService.requirePlannable(principal))
	if err == nil {
		moved.Plan, err = s.planService.shownConfigPlan(ctx, plan, true)
	}
	moved.PlanError = err
	return moved, nil
}
