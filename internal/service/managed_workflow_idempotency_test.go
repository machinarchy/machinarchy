package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The stored forms are pinned: a change here refuses the right retry of a
// request an earlier release stored. Add a version instead.
func TestIdempotencyFingerprintForms(t *testing.T) {
	t.Parallel()
	run, err := SubmitRequest{HostIDs: []resource.ID{"b", "a"}, TaskRequest: TaskRequest{Concurrency: 2, Reason: " why ",
		Task: resource.TaskSpec{Name: "exec.run", Input: []byte(`{"argv": ["uptime"]}`), TimeoutSeconds: 30}}}.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	const runForm = `{"hostIds":["a","b"],"task":{"name":"exec.run","input":{"argv":["uptime"]},"timeoutSeconds":30},"concurrency":2,"reason":"why"}`
	if string(run) != "v1:"+runForm {
		t.Errorf("run = %s", run)
	}
	start, err := workflowRunRequest{WorkflowID: "w", WorkflowRunSettings: resource.WorkflowRunSettings{HostIDs: []resource.ID{"b", "a"}, BatchSize: 1,
		Plans: []resource.WorkflowPlanReference{{PlanID: "q", Hash: "2"}, {PlanID: "p", Hash: "1"}}}}.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if want := `v1:{"workflowId":"w","hostIds":["b","a"],"batchSize":1,"failureThreshold":1,"plans":[{"planId":"p","hash":"1"},{"planId":"q","hash":"2"}]}`; string(start) != want {
		t.Errorf("workflow start = %s", start)
	}

	for stored, want := range map[string]bool{
		runForm:                               true, // stored before fingerprints had a version
		"v1:" + runForm:                       true,
		"v2:" + runForm:                       false,
		strings.Replace(runForm, "2", "3", 1): false,
		"":                                    false,
	} {
		if got := sameFingerprint([]byte(stored), run); got != want {
			t.Errorf("same as %q = %t, want %t", stored, got, want)
		}
	}
}

// A key stored by a release without fingerprint versions still finds its run.
func TestSubmitIdempotentMatchesAnUnversionedFingerprint(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 1)
		request := SubmitRequest{HostIDs: hosts, TaskRequest: TaskRequest{Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}}
		current, err := request.fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		// The older release: the same bytes without a version.
		older := context.WithValue(ctx, idempotencyContextKey{}, idempotency{key: "old-1", fingerprint: current[len("v1:"):]})
		first, err := f.service.SubmitOperation(older, f.operator, hosts, request.TaskRequest)
		if err != nil {
			t.Fatal(err)
		}
		again, err := f.service.SubmitIdempotent(ctx, f.operator, "old-1", request, func(context.Context) (*resource.Operation, error) {
			t.Error("the retry ran again")
			return nil, errors.New("ran")
		})
		if err != nil || again.ID != first.ID {
			t.Fatalf("retry over the upgrade = %+v, %v", again, err)
		}
	})
}

func TestStartWorkflowRunIdempotent(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		ids := approvalHosts(t, f, 2)
		if _, err := f.service.CreateWorkflow(ctx, f.operator, "maintain", []byte(twoSteps)); err != nil {
			t.Fatal(err)
		}
		settings := resource.WorkflowRunSettings{HostIDs: ids, BatchSize: 1}

		// Sent several times at once, it starts one run and every sender gets it.
		const senders = 6
		runs, failures := make([]*resource.WorkflowRun, senders), make([]error, senders)
		var wg sync.WaitGroup
		for i := range senders {
			wg.Go(func() {
				runs[i], failures[i] = f.service.StartWorkflowRunIdempotent(ctx, f.operator, "once", "maintain", settings)
			})
		}
		wg.Wait()
		for i, err := range failures {
			if err != nil || runs[i].ID != runs[0].ID || runs[i].IdempotencyKey != "once" {
				t.Fatalf("sender %d = %+v, %v", i, runs[i], err)
			}
		}
		first := runs[0]
		if events := auditActions(t, f, domain.AuditWorkflowRunCreated); len(events) != 1 {
			t.Fatalf("created events = %d, want 1", len(events))
		}

		// The key stays with who created the run, also when someone else resumed it.
		if _, err := f.service.PauseWorkflowRun(ctx, f.owner, first.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.ResumeWorkflowRun(ctx, f.owner, first.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.AbortWorkflowRun(ctx, f.operator, first.ID); err != nil {
			t.Fatal(err)
		}
		// A new version, a stricter policy and a new API token change nothing for a repeat.
		workflow, err := f.service.GetWorkflow(ctx, f.operator, "maintain")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.PublishWorkflowVersion(ctx, f.operator, workflow.ID, 1, []byte(gatedSteps)); err != nil {
			t.Fatal(err)
		}
		f.execution.Store(&domain.ExecutionPolicy{})
		again, err := f.service.StartWorkflowRunIdempotent(ctx, tokenOf(f.operator), "once", string(workflow.ID), settings)
		if err != nil || again.ID != first.ID || again.State != resource.WorkflowRunAborted || again.Version != 1 {
			t.Fatalf("repeat = %+v, %v", again, err)
		}
		// Without the key the same start is refused, so the repeat checked nothing.
		if _, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings); !errors.Is(err, domain.ErrExecutionNotAllowed) {
			t.Fatalf("a new start with execution off = %v", err)
		}
		other := settings
		other.BatchSize = 2
		if _, err := f.service.StartWorkflowRunIdempotent(ctx, f.operator, "once", "maintain", other); !errors.Is(err, resource.ErrIdempotencyKeyReused) {
			t.Fatalf("another request = %v", err)
		}
		if _, err := f.service.StartWorkflowRunIdempotent(ctx, f.reader, "once", "maintain", settings); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("a reader = %v", err)
		}
		elsewhere := f.operator
		elsewhere.WorkspaceID++
		if _, err := f.service.StartWorkflowRunIdempotent(ctx, elsewhere, "once", "maintain", settings); !errors.Is(err, resource.ErrWorkflowNotFound) {
			t.Fatalf("another workspace = %v", err)
		}
		if _, _, err := f.service.WorkflowRunService.workflowRuns.FindWorkflowRunByKey(ctx, elsewhere.WorkspaceID, f.operator.UserID, "once"); !errors.Is(err, resource.ErrWorkflowRunNotFound) {
			t.Fatalf("the key in another workspace = %v", err)
		}
		if events := auditActions(t, f, domain.AuditWorkflowRunCreated); len(events) != 1 {
			t.Fatalf("created events after the repeats = %d, want 1", len(events))
		}
	})
}

// A refusal names the unfinished run only to someone who may see that run.
func TestBusyWorkflowHostNamesTheRunToThoseWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		held := newRun(t, f, twoSteps, 1, 1, 1)
		settings := resource.WorkflowRunSettings{HostIDs: []resource.ID{held.Hosts[0].Target.HostID}, BatchSize: 1}
		_, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if !errors.Is(err, resource.ErrWorkflowHostBusy) || !strings.Contains(err.Error(), string(held.ID)) {
			t.Fatalf("busy = %v", err)
		}
		busy := &resource.WorkflowHostBusyError{RunID: held.ID}
		blind, elsewhere := f.operator, f.operator
		blind.Role = ""
		elsewhere.WorkspaceID++
		for name, who := range map[string]domain.Principal{"no role": blind, "another workspace": elsewhere} {
			err := f.service.nameBusyRun(ctx, who, busy)
			if !errors.Is(err, resource.ErrWorkflowHostBusy) || strings.Contains(err.Error(), string(held.ID)) {
				t.Errorf("%s = %v", name, err)
			}
		}
		if strings.Contains(busy.Error(), string(held.ID)) {
			t.Error("the store's error names the run by itself")
		}

		// An ended run holds nothing.
		if _, err := f.service.AbortWorkflowRun(ctx, f.operator, held.ID); err != nil {
			t.Fatal(err)
		}
		settle(t, f, held.ID, time.Now())
		if _, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings); err != nil {
			t.Fatalf("after the run ended = %v", err)
		}
	})
}
