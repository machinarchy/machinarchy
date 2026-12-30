package service

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A listed program behind sudo waits, however the run is started.
func TestAWrappedProgramWaitsForApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	policy := domain.RunApprovalPolicy{Programs: []string{"systemctl"}, TTL: time.Hour}
	wrapped := []string{"sudo", "-n", "systemctl", "restart", "nginx.service"}

	typed := newFiringFixture(t, 1)
	setRunApproval(typed.service, policy)
	op, err := typed.service.SubmitOperation(ctx, typed.operator, typed.hosts, run(wrapped...))
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		t.Fatalf("typed run: state %s, %v", op.Status.State, err)
	}
	schedule := typed.create(t, typed.owner, "nightly", scheduleSpec(wrapped, typed.hosts...))
	firing := typed.fire(t, schedule.ID, 0)
	fired, err := typed.service.GetOperation(ctx, typed.owner, firing.OperationID)
	if err != nil || fired.Status.State != resource.OperationPendingApproval {
		t.Fatalf("scheduled run: %+v, %v", fired, err)
	}

	f := newManagedFixture(t)
	setRunApproval(f.service, policy)
	workflow := newRun(t, f, `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: restart, kind: run, argv: [sudo, -n, systemctl, restart, nginx.service], timeoutSeconds: 60}
`, 1, 1, 0)
	if workflow.State != resource.WorkflowRunPendingApproval {
		t.Fatalf("workflow run: %s", workflow.State)
	}
}
