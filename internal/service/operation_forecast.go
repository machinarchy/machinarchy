package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// RunPreview is what a preview wants to know about: a task, or a template in
// its place.
type RunPreview struct {
	Task     resource.TaskSpec `json:"task"`
	Template *TemplateRun      `json:"template,omitempty"`
}

// TaskName is the task that would run.
func (r RunPreview) TaskName() string {
	if r.Template != nil && r.Task.Name == "" {
		return resource.TaskExecRun
	}
	return r.Task.Name
}

// ForecastRun says what a submission of run on hosts would do now, by the
// functions that the submission uses. It is nil for a caller who may not run it
// there: what the rules and the allowed programs are is not for them, and
// neither is what is wrong with the request. Whoever can ask an owner for it gets
// the forecast of the request (forecastRequest).
func (s *OperationService) ForecastRun(ctx context.Context, principal domain.Principal, hosts []resource.Host, run RunPreview) (*resource.RunForecast, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return nil, nil
	}
	asks := run.Template == nil && s.builder.rules.asksAnOwner(principal, TaskRequest{Task: run.Task, AskApproval: true})
	caller := &targetCaller{principal: principal, asks: asks}
	environmentIDs := make([]int, len(hosts))
	for i, host := range hosts {
		environmentIDs[i] = host.Metadata.EnvironmentID
	}
	err := caller.requireRun(ctx, s.scope.environments, environmentIDs)
	if err == nil && len(caller.missing) > 0 {
		return s.builder.forecastRequest(ctx, principal, caller.missing, run.Task)
	}
	if errors.Is(err, domain.ErrPermissionDenied) || err == nil && !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task := run.Task
	if run.Template != nil {
		if task.Name != "" || len(task.Input) > 0 || task.TimeoutSeconds != 0 {
			return nil, fmt.Errorf("%w: give either task or template, not both", domain.ErrInvalidInput)
		}
		var err error
		if _, _, task, err = s.templateTask(ctx, principal.WorkspaceID, *run.Template); err != nil {
			return nil, err
		}
	}
	task, definition, err := checkTask(task)
	if err != nil {
		return nil, err
	}
	if definition.OwnerOnly && !principal.Role.Allows(domain.PermissionRunsElevate) {
		return nil, nil
	}
	rules := s.builder.rules
	if err := task.CheckPolicy(rules.policy()); err != nil {
		if errors.Is(err, domain.ErrExecutionNotAllowed) {
			return &resource.RunForecast{Refusal: err.Error()}, nil
		}
		return nil, err
	}
	forecast := &resource.RunForecast{Allowed: true, Reasons: task.ApprovalReasons(rules.approval, len(hosts)),
		WaitSeconds: int(rules.approvalTTL().Seconds())}
	forecast.NeedsApproval = len(forecast.Reasons) > 0
	forecast.Approver, err = s.approvers.whoCanApprove(ctx, principal, rules.now().Add(rules.approvalTTL()))
	return forecast, err
}

// checkTask is the part of a submission's checks that looks at the task alone.
func checkTask(task resource.TaskSpec) (resource.TaskSpec, resource.TaskDefinition, error) {
	var none resource.TaskDefinition
	task, err := task.Normalized()
	if err != nil {
		return task, none, err
	}
	definition, err := task.Definition()
	if err != nil {
		return task, none, err
	}
	if definition.Internal {
		return task, none, errInternalTask(task.Name)
	}
	// A bad command is reported as such, before the policy refuses it.
	if definition.ExecutionPolicy {
		if err := domain.ValidateArgv(task.Argv()); err != nil {
			return task, none, err
		}
	}
	return task, definition, nil
}
