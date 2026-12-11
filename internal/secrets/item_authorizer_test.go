package secrets

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type gatePlans struct {
	ItemBindingReader
	plan *resource.ConfigPlan
}

func (g gatePlans) GetConfigPlanByOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.ConfigPlan, error) {
	return nil, resource.ErrConfigPlanNotFound
}

func (g gatePlans) GetConfigPlanByGateOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.ConfigPlan, error) {
	if g.plan == nil {
		return nil, resource.ErrConfigPlanNotFound
	}
	return g.plan, nil
}

// A health gate's observation is authorized through its rollout's plan, only
// for a Host that plan was allowed to send to.
func TestItemAuthorizerPlanOfAGateOperation(t *testing.T) {
	plan := &resource.ConfigPlan{Hosts: []resource.ConfigPlanHost{
		{Target: resource.OperationTargetSpec{HostID: "sent"}},
		{Target: resource.OperationTargetSpec{HostID: "excluded"}, Excluded: resource.ExcludedAcceptanceRequired},
	}}
	operation := &resource.Operation{OwnerKind: resource.RolloutOwnerKind,
		Spec: resource.OperationSpec{Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve}}}
	for _, test := range []struct {
		name    string
		host    resource.ID
		owner   string
		plan    *resource.ConfigPlan
		allowed bool
	}{
		{"a planned Host", "sent", resource.RolloutOwnerKind, plan, true},
		{"an excluded Host", "excluded", resource.RolloutOwnerKind, plan, false},
		{"a Host not in the plan", "other", resource.RolloutOwnerKind, plan, false},
		{"the gate is not checking", "sent", resource.RolloutOwnerKind, nil, false},
		{"a workflow health check", "sent", resource.WorkflowRunOwnerKind, plan, true},
		{"the workflow is not checking", "sent", resource.WorkflowRunOwnerKind, nil, false},
		{"no rollout owns the Operation", "sent", "", plan, false},
	} {
		operation.OwnerKind = test.owner
		authorizer := &ItemAuthorizer{reader: gatePlans{plan: test.plan}}
		_, err := authorizer.plan(context.Background(), 1, operation, test.host)
		if (err == nil) != test.allowed || (err != nil && !errors.Is(err, ErrUnauthorized)) {
			t.Errorf("%s = %v", test.name, err)
		}
	}
}
