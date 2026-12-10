package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Workflows (ADR-088 §1, §3, §6). Reading needs operations:read; arguments and
// task inputs are hidden without runs:execute. Writing a version needs
// runs:execute. The store audits every write. Running one is in
// managed_workflow_runs.go.

var errNoWorkflows = fmt.Errorf("%w: this server stores no workflows", domain.ErrInvalidInput)

func (s *ManagedResourceService) authorizeWorkflows(principal domain.Principal, permission domain.Permission) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(permission) {
		return domain.ErrPermissionDenied
	}
	if s.workflows == nil {
		return errNoWorkflows
	}
	return nil
}

// parseWorkflow parses a submitted document and applies the execution setting
// and allow list to every command in it. A run checks them again.
func (s *ManagedResourceService) parseWorkflow(document []byte) (*resource.ParsedWorkflow, error) {
	parsed, err := resource.ParseWorkflowDocument(document)
	if err != nil {
		return nil, err
	}
	policy := s.policy()
	for _, task := range parsed.Document.Tasks() {
		if err := task.CheckPolicy(policy); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

// CreateWorkflow stores a Workflow with its first version.
func (s *ManagedResourceService) CreateWorkflow(ctx context.Context, principal domain.Principal, name string, document []byte) (*resource.Workflow, error) {
	if err := s.authorizeWorkflows(principal, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	parsed, err := s.parseWorkflow(document)
	if err != nil {
		return nil, err
	}
	workflow, first, err := resource.NewWorkflow(principal.WorkspaceID, name, parsed, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.workflows.CreateWorkflow(ctx, workflow, first); err != nil {
		return nil, err
	}
	return workflow, nil
}

// PublishWorkflowVersion adds the version after expected, the latest the caller
// saw. Earlier versions are unchanged.
func (s *ManagedResourceService) PublishWorkflowVersion(ctx context.Context, principal domain.Principal, id resource.ID,
	expected uint64, document []byte) (*resource.WorkflowVersion, error) {
	if err := s.authorizeWorkflows(principal, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	workflow, err := s.workflows.GetWorkflow(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if expected != workflow.LatestVersion {
		return nil, resource.ErrConflict
	}
	parsed, err := s.parseWorkflow(document)
	if err != nil {
		return nil, err
	}
	version := resource.NewWorkflowVersion(principal.WorkspaceID, workflow.ID, expected+1, parsed, principal.UserID, time.Now().UTC())
	if err := s.workflows.PublishWorkflowVersion(ctx, version); err != nil {
		return nil, err
	}
	return version, nil
}

// GetWorkflow finds a Workflow by ID or name.
func (s *ManagedResourceService) GetWorkflow(ctx context.Context, principal domain.Principal, ref string) (*resource.Workflow, error) {
	if err := s.authorizeWorkflows(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	return s.workflows.GetWorkflow(ctx, principal.WorkspaceID, ref)
}

func (s *ManagedResourceService) ListWorkflows(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Workflow], error) {
	if err := s.authorizeWorkflows(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.workflows.ListWorkflows(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.Workflow]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

// GetWorkflowVersion returns one version of the Workflow ref names.
func (s *ManagedResourceService) GetWorkflowVersion(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.WorkflowVersion, error) {
	workflow, err := s.GetWorkflow(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	version, err := s.workflows.GetWorkflowVersion(ctx, principal.WorkspaceID, workflow.ID, number)
	if err != nil {
		return nil, err
	}
	if !principal.Role.Allows(domain.PermissionRunsExecute) {
		if err := version.Redact(); err != nil {
			return nil, err
		}
	}
	return version, nil
}

// ListWorkflowVersions lists versions without their documents.
func (s *ManagedResourceService) ListWorkflowVersions(ctx context.Context, principal domain.Principal, ref string,
	after uint64, limit int) (*resource.Page[resource.WorkflowVersion], error) {
	workflow, err := s.GetWorkflow(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.workflows.ListWorkflowVersions(ctx, principal.WorkspaceID, workflow.ID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.WorkflowVersion]{Items: found}
	if len(found) == limit {
		page.NextCursor = fmt.Sprint(found[len(found)-1].Number)
	}
	return page, nil
}
