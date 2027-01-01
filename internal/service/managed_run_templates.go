package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Run templates (ADR-106). Listing them needs operations:read, which shows
// names and descriptions only. Reading a revision, writing and running one
// need runs:execute. The store audits every write.

// defaultTemplateConcurrency is what `machinarchy run` uses.
const defaultTemplateConcurrency = 5

// TemplateRun is what a run takes from a template in place of a task.
type TemplateRun struct {
	// Ref is the template's ID or name.
	Ref string `json:"ref"`
	// Revision is the revision to run; 0 means the latest.
	Revision uint64 `json:"revision,omitempty"`
	// Values gives each parameter by name.
	Values map[string]string `json:"values,omitempty"`
	// Detach runs the command under a supervisor on each Host.
	Detach bool `json:"detach,omitempty"`
	// TimeoutSeconds replaces the template's timeout.
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
}

// TemplateRunRequest is a TemplateRun with where and how it runs. Without
// HostIDs and Targets it runs on the template's default target.
type TemplateRunRequest struct {
	Template          TemplateRun
	HostIDs           []resource.ID
	Targets           *domain.TargetRule
	ExpectTargetsHash string
	Concurrency       int
	Retry             *resource.RetrySpec
	RetryOf           resource.ID
	Reason            string
	// SkipUnsupported: see TaskRequest.
	SkipUnsupported bool
	// AskApproval: see TaskRequest.
	AskApproval bool
}

func (s *RunTemplateService) authorizeRunTemplates(principal domain.Principal, permission domain.Permission) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(permission) {
		return domain.ErrPermissionDenied
	}
	return nil
}

// CreateRunTemplate stores a template with its first revision. Nothing runs,
// and the execution policy is checked when a run is submitted.
func (s *RunTemplateService) CreateRunTemplate(ctx context.Context, principal domain.Principal, name string,
	spec resource.RunTemplateSpec) (*resource.RunTemplate, error) {
	if err := s.authorizeRunTemplates(principal, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	template, first, err := resource.NewRunTemplate(principal.WorkspaceID, name, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.templates.CreateRunTemplate(ctx, template, first); err != nil {
		return nil, err
	}
	return template, nil
}

// RunTemplateCheck describes a template that create would accept.
type RunTemplateCheck struct {
	// Parameters are the names a run may give a value for, in argument order.
	Parameters []string `json:"parameters"`
}

// ValidateRunTemplate checks a template as CreateRunTemplate does, for the
// callers who may create one, and stores nothing.
func (s *RunTemplateService) ValidateRunTemplate(_ context.Context, principal domain.Principal, spec resource.RunTemplateSpec) (*RunTemplateCheck, error) {
	if err := s.authorizeRunTemplates(principal, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	// The revision a create would store; it is thrown away.
	revision, err := resource.NewRunTemplateRevision(principal.WorkspaceID, "", 1, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	check := &RunTemplateCheck{Parameters: []string{}}
	for _, arg := range revision.Spec.Args {
		if arg.Param != nil {
			check.Parameters = append(check.Parameters, arg.Param.Name)
		}
	}
	return check, nil
}

// PublishRunTemplateRevision adds the revision after expected, the latest the
// caller saw.
func (s *RunTemplateService) PublishRunTemplateRevision(ctx context.Context, principal domain.Principal, ref string,
	expected uint64, spec resource.RunTemplateSpec) (*resource.RunTemplateRevision, error) {
	if err := s.authorizeRunTemplates(principal, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	template, err := s.templates.GetRunTemplate(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	if expected != template.LatestRevision {
		return nil, resource.ErrConflict
	}
	revision, err := resource.NewRunTemplateRevision(principal.WorkspaceID, template.ID, expected+1, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.templates.PublishRunTemplateRevision(ctx, revision); err != nil {
		return nil, err
	}
	return revision, nil
}

// DeleteRunTemplate stops new runs from a template.
func (s *RunTemplateService) DeleteRunTemplate(ctx context.Context, principal domain.Principal, ref string) error {
	if err := s.authorizeRunTemplates(principal, domain.PermissionRunsExecute); err != nil {
		return err
	}
	template, err := s.templates.GetRunTemplate(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return err
	}
	return s.templates.DeleteRunTemplate(ctx, principal.WorkspaceID, template.ID)
}

// GetRunTemplate finds a template by ID or name.
func (s *RunTemplateService) GetRunTemplate(ctx context.Context, principal domain.Principal, ref string) (*resource.RunTemplate, error) {
	if err := s.authorizeRunTemplates(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	return s.templates.GetRunTemplate(ctx, principal.WorkspaceID, ref)
}

func (s *RunTemplateService) ListRunTemplates(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.RunTemplate], error) {
	if err := s.authorizeRunTemplates(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.templates.ListRunTemplates(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.RunTemplate]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

// GetRunTemplateRevision returns one revision with its program and arguments.
func (s *RunTemplateService) GetRunTemplateRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.RunTemplateRevision, error) {
	// In full for whoever runs commands somewhere; writing stays with the
	// workspace role (ADR-131 §2).
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !worksSomewhere(principal, domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	template, err := s.templates.GetRunTemplate(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	return s.templates.GetRunTemplateRevision(ctx, principal.WorkspaceID, template.ID, number)
}

// templateTask is the task that run makes from its template.
func (s *OperationService) templateTask(ctx context.Context, workspaceID domain.WorkspaceID, run TemplateRun) (*resource.RunTemplate,
	*resource.RunTemplateRevision, resource.TaskSpec, error) {
	var none resource.TaskSpec
	template, err := s.operations.GetRunTemplate(ctx, workspaceID, run.Ref)
	if err != nil {
		return nil, nil, none, err
	}
	number := run.Revision
	if number == 0 {
		number = template.LatestRevision
	}
	revision, err := s.operations.GetRunTemplateRevision(ctx, workspaceID, template.ID, number)
	if err != nil {
		return nil, nil, none, err
	}
	argv, err := revision.Spec.Argv(run.Values)
	if err != nil {
		return nil, nil, none, err
	}
	timeout := run.TimeoutSeconds
	if timeout == 0 {
		timeout = revision.Spec.TimeoutSeconds
	}
	return template, revision, resource.ExecTask(argv, run.Detach, timeout), nil
}

// SubmitFromTemplate builds a run from a stored revision and submits it as any
// run: the template grants nothing (ADR-106 §2).
func (s *OperationService) SubmitFromTemplate(ctx context.Context, principal domain.Principal, request TemplateRunRequest) (*resource.Operation, error) {
	asked := TaskRequest{AskApproval: request.AskApproval}
	if err := s.builder.rules.MaySubmit(principal, asked, true); err != nil {
		return nil, err
	}
	// The hosts that were named are checked before the template is looked up, so
	// that a refusal does not tell whether it exists (ADR-139 §3).
	if err := s.targets.requireNamed(ctx, principal, request.HostIDs, request.Targets); err != nil {
		return nil, s.builder.rules.notGranted(principal, asked, true, err)
	}
	run := request.Template
	template, revision, task, err := s.templateTask(ctx, principal.WorkspaceID, run)
	if err != nil {
		return nil, err
	}
	spec := revision.Spec
	retry := request.Retry
	// A detached run takes no retry, so the template's default is left out.
	if retry == nil && !run.Detach {
		retry = spec.Retry
	}

	hostIDs, rule := request.HostIDs, request.Targets
	if len(hostIDs) == 0 && rule == nil {
		if rule = spec.Targets; rule == nil {
			return nil, fmt.Errorf("%w: give hostIds or targets; the template has no default target", domain.ErrInvalidInput)
		}
	}
	var leftOut []resource.LeftOutHost
	switch {
	case rule != nil && request.SkipUnsupported:
		hostIDs, leftOut, err = s.targets.ruleHostsSkipping(ctx, s.builder.profiles, &targetCaller{principal: principal}, *rule, request.ExpectTargetsHash)
	case rule != nil:
		hostIDs, err = s.targets.ruleHosts(ctx, principal, *rule, request.ExpectTargetsHash)
	}
	if err != nil {
		return nil, s.builder.rules.notGranted(principal, asked, true, err)
	}
	concurrency := request.Concurrency
	if concurrency == 0 {
		concurrency = spec.Concurrency
	}
	if concurrency == 0 {
		// A detached run still works on all its hosts together, as before.
		most := defaultTemplateConcurrency
		if run.Detach {
			most = resource.MaxDetachedRunConcurrency
		}
		concurrency = max(1, min(len(hostIDs), most))
	}

	operation, err := s.builder.newOperation(ctx, principal, hostIDs,
		TaskRequest{Task: task, Concurrency: concurrency, Retry: retry, Reason: request.Reason, AskApproval: request.AskApproval, leftOut: leftOut})
	if err != nil {
		return nil, s.builder.rules.notGranted(principal, asked, true, err)
	}
	operation.Spec.Template = &resource.RunTemplateRef{ID: template.ID, Name: template.Name, Revision: revision.Number}
	if err := s.linkRetry(ctx, principal, operation, request.RetryOf); err != nil {
		return nil, err
	}
	if err := s.createOperation(ctx, operation); err != nil {
		return nil, err
	}
	return operation, nil
}
