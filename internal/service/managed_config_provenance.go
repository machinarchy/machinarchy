package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// maxProvenanceOperations bounds the apply Operations listed for one plan.
const maxProvenanceOperations = 200

// ConfigProvenance traces what a plan changed back to its revision and the
// people behind it: revision → plan → Operations → audit events.
type ConfigProvenance struct {
	AssignmentID resource.ID `json:"assignmentId"`
	// Revision is the planned one. createdAt and createdBy are zero when its
	// Configuration was deleted before this was recorded (schema 39).
	Revision ExplainRevision      `json:"revision"`
	Plan     ConfigProvenancePlan `json:"plan"`
	// Applies are every apply of the plan, newest first; none when it was never
	// applied.
	Applies []ConfigProvenanceApply `json:"applies"`
	// AuditIncluded says the caller may read the audit trail.
	AuditIncluded bool `json:"auditIncluded"`
	// Events are the audit events of the revision, the plan and its Operations,
	// in chain order. Events pruned from the trail are not listed.
	Events []domain.AuditEvent `json:"events,omitempty"`
	// Truncated: more Operations or events exist than are listed.
	Truncated bool `json:"truncated,omitempty"`
}

// ConfigProvenancePlan is the plan and who requested it. A drift check's plan
// has no user.
type ConfigProvenancePlan struct {
	ID        resource.ID       `json:"id"`
	CreatedAt time.Time         `json:"createdAt"`
	CreatedBy resource.ActorRef `json:"createdBy"`
}

// ConfigProvenanceApply is one apply of a plan: one request, all batches of a
// rollout, or all steps of a workflow run.
type ConfigProvenanceApply struct {
	CreatedAt     time.Time                   `json:"createdAt"`
	CreatedBy     resource.ActorRef           `json:"createdBy"`
	RolloutID     resource.ID                 `json:"rolloutId,omitempty"`
	WorkflowRunID resource.ID                 `json:"workflowRunId,omitempty"`
	Operations    []ConfigProvenanceOperation `json:"operations"`
}

// ConfigProvenanceOperation is one Operation of an apply.
type ConfigProvenanceOperation struct {
	ID        resource.ID             `json:"id"`
	CreatedAt time.Time               `json:"createdAt"`
	CreatedBy resource.ActorRef       `json:"createdBy"`
	State     resource.OperationState `json:"state"`
	// Approval is set when the Operation needed one, with who decided.
	Approval *resource.OperationApproval `json:"approval,omitempty"`
	Hosts    []ConfigProvenanceHost      `json:"hosts"`
}

// ConfigProvenanceHost is one Host an Operation targets.
type ConfigProvenanceHost struct {
	HostID resource.ID          `json:"hostId"`
	Name   string               `json:"name"`
	State  resource.TargetState `json:"state"`
}

// GetConfigPlanProvenance traces a plan and every apply of it.
func (s *ConfigReportService) GetConfigPlanProvenance(ctx context.Context, principal domain.Principal, planID resource.ID) (*ConfigProvenance, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	plan, err := s.configurations.GetRecordedConfigPlan(ctx, principal.WorkspaceID, planID)
	if err != nil {
		return nil, err
	}
	return s.configProvenance(ctx, principal, plan)
}

// GetOperationProvenance traces the plan an Operation applied.
func (s *ConfigReportService) GetOperationProvenance(ctx context.Context, principal domain.Principal, operationID resource.ID) (*ConfigProvenance, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	plan, err := s.configurations.GetRecordedConfigPlanByApplyOperation(ctx, principal.WorkspaceID, operationID)
	if err != nil {
		return nil, err
	}
	return s.configProvenance(ctx, principal, plan)
}

func (s *ConfigReportService) configProvenance(ctx context.Context, principal domain.Principal, plan *resource.ConfigPlan) (*ConfigProvenance, error) {
	workspace := principal.WorkspaceID
	result := &ConfigProvenance{AssignmentID: plan.AssignmentID, AuditIncluded: s.explainsAudit(principal),
		Revision: ExplainRevision{ConfigurationID: plan.ConfigurationID, Number: plan.Revision, SHA256: plan.DocumentSHA256},
		Plan:     ConfigProvenancePlan{ID: plan.ID, CreatedAt: plan.CreatedAt, CreatedBy: plan.CreatedBy},
		Applies:  []ConfigProvenanceApply{}}
	revision, err := s.configurations.GetRecordedRevision(ctx, workspace, plan.ConfigurationID, plan.Revision)
	switch {
	case err == nil:
		result.Revision.CreatedAt, result.Revision.CreatedBy = revision.CreatedAt, revision.CreatedBy
		result.Revision.Source, result.Revision.Review = revision.Source, revision.Review
	case !errors.Is(err, resource.ErrConfigurationRevisionNotFound):
		return nil, err
	}
	ids, err := s.configurations.ListConfigApplyHistory(ctx, workspace, plan.ID, maxProvenanceOperations+1)
	if err != nil {
		return nil, err
	}
	if len(ids) > maxProvenanceOperations {
		ids, result.Truncated = ids[:maxProvenanceOperations], true
	}
	// Operations of one apply share their owner or, without one, their instant.
	type applyKey struct {
		owner resource.ID
		at    int64
	}
	applies := map[applyKey]int{}
	for _, id := range ids {
		operation, err := s.operations.GetOperation(ctx, workspace, id)
		if err != nil {
			return nil, err
		}
		key := applyKey{at: operation.CreatedAt.UnixNano()}
		if operation.OwnerKind == resource.RolloutOwnerKind || operation.OwnerKind == resource.WorkflowRunOwnerKind {
			key = applyKey{owner: operation.OwnerID}
		}
		i, ok := applies[key]
		if !ok {
			i = len(result.Applies)
			applies[key] = i
			apply := ConfigProvenanceApply{Operations: []ConfigProvenanceOperation{}}
			switch operation.OwnerKind {
			case resource.RolloutOwnerKind:
				apply.RolloutID = operation.OwnerID
			case resource.WorkflowRunOwnerKind:
				apply.WorkflowRunID = operation.OwnerID
			}
			result.Applies = append(result.Applies, apply)
		}
		entry := ConfigProvenanceOperation{ID: operation.ID, CreatedAt: operation.CreatedAt, CreatedBy: operation.CreatedBy,
			State: operation.Status.State, Approval: operation.Status.Approval, Hosts: []ConfigProvenanceHost{}}
		for _, target := range operation.Status.Targets {
			entry.Hosts = append(entry.Hosts, ConfigProvenanceHost{HostID: target.Spec.HostID, Name: target.Spec.DisplayName, State: target.State})
		}
		apply := &result.Applies[i]
		apply.Operations = append(apply.Operations, entry)
		// Newest first, so the last one seen started the apply.
		apply.CreatedAt, apply.CreatedBy = operation.CreatedAt, operation.CreatedBy
	}
	if result.AuditIncluded {
		if err := s.provenanceEvents(ctx, plan, ids, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// provenanceEvents collects the audit events that name the revision, the plan
// or one of its apply Operations.
func (s *ConfigReportService) provenanceEvents(ctx context.Context, plan *resource.ConfigPlan, operations []resource.ID, result *ConfigProvenance) error {
	list := func(filter domain.AuditFilter) ([]domain.AuditEvent, error) {
		filter.Limit = domain.MaxAuditPageSize
		events, err := s.auditTrail.ListAuditEvents(ctx, plan.WorkspaceID, filter)
		result.Truncated = result.Truncated || len(events) == domain.MaxAuditPageSize
		return events, err
	}
	published, err := list(domain.AuditFilter{TargetType: domain.AuditTargetConfiguration, TargetID: string(plan.ConfigurationID)})
	if err != nil {
		return err
	}
	number := strconv.FormatUint(plan.Revision, 10)
	for _, event := range published {
		// Not the deletion, which names the latest revision.
		if event.Details["revision"] == number && event.Action != domain.AuditConfigurationDeleted {
			result.Events = append(result.Events, event)
		}
	}
	events, err := list(domain.AuditFilter{TargetType: domain.AuditTargetAssignment, TargetID: string(plan.AssignmentID), PlanID: string(plan.ID)})
	if err != nil {
		return err
	}
	result.Events = append(result.Events, events...)
	for _, id := range operations {
		if events, err = list(domain.AuditFilter{TargetType: domain.AuditTargetOperation, TargetID: string(id)}); err != nil {
			return err
		}
		result.Events = append(result.Events, events...)
	}
	slices.SortFunc(result.Events, func(a, b domain.AuditEvent) int { return cmp.Compare(a.ID, b.ID) })
	return nil
}
