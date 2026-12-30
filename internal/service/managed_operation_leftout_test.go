package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// mixedHosts is two SSH hosts, which run programs, and one agent host, which
// does not.
func mixedHosts(t *testing.T, f *managedFixture) (ssh []resource.ID, agent resource.ID) {
	t.Helper()
	ssh = approvalHosts(t, f, 2)
	profile, err := f.service.CreateAccessProfile(context.Background(), f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host, err := f.service.CreateHost(context.Background(), f.owner, "db-agent", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID})
	if err != nil {
		t.Fatal(err)
	}
	return ssh, host.Metadata.ID
}

var everyHost = domain.TargetRule{All: true}

func TestPreviewOfAProgramNamesTheHostsItLeavesOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	_, agent := mixedHosts(t, f)

	plain, err := f.service.PreviewTargets(ctx, f.operator, everyHost)
	if err != nil || len(plain.Matched) != 3 || len(plain.LeftOut) != 0 {
		t.Fatalf("preview without a task = %+v, %v", plain, err)
	}
	split, err := f.service.PreviewRun(ctx, f.operator, everyHost, resource.TaskExecRun)
	if err != nil || len(split.Matched) != 2 || len(split.LeftOut) != 1 {
		t.Fatalf("preview of a program = %+v, %v", split, err)
	}
	left := split.LeftOut[0]
	if left.HostID != agent || left.DisplayName != "db-agent" || left.Reason != resource.LeftOutAgent {
		t.Fatalf("left out = %+v", left)
	}
	// The hash covers both lists: it is neither that of all hosts nor that of
	// those that run.
	if split.TargetsHash == plain.TargetsHash || split.TargetsHash == resource.HostTargetsHash(split.Matched) {
		t.Fatalf("hash %q does not cover both lists", split.TargetsHash)
	}
	// A capability is never split: it is refused as before.
	facts, err := f.service.PreviewRun(ctx, f.operator, everyHost, "service.status")
	if err != nil || len(facts.LeftOut) != 0 || facts.TargetsHash != plain.TargetsHash {
		t.Fatalf("preview of a capability = %+v, %v", facts, err)
	}
	if _, err := f.service.PreviewRun(ctx, f.operator, everyHost, "Not A Task"); err == nil {
		t.Fatal("a task name that is none was accepted")
	}
}

func TestNothingIsLeftOutUnlessAsked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	mixedHosts(t, f)
	split, err := f.service.PreviewRun(ctx, f.operator, everyHost, resource.TaskExecRun)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.service.PreviewTargets(ctx, f.operator, everyHost)
	if err != nil {
		t.Fatal(err)
	}
	for name, hash := range map[string]string{"no hash": "", "hash of all": plain.TargetsHash, "hash of the split": split.TargetsHash} {
		op, err := f.service.SubmitOperationForRule(ctx, f.operator, everyHost, hash, run("uptime"))
		if op != nil || err == nil {
			t.Fatalf("%s: a run without skipUnsupported was accepted", name)
		}
	}
	skip := run("uptime")
	skip.SkipUnsupported = true
	for name, c := range map[string]struct {
		hash string
		want error
	}{"without a preview": {"", domain.ErrInvalidInput}, "with the hash of all hosts": {plain.TargetsHash, resource.ErrTargetsChanged}} {
		if _, err := f.service.SubmitOperationForRule(ctx, f.operator, everyHost, c.hash, skip); !errors.Is(err, c.want) {
			t.Fatalf("%s = %v, want %v", name, err, c.want)
		}
	}
	op, err := f.service.SubmitOperationForRule(ctx, f.operator, everyHost, split.TargetsHash, skip)
	if err != nil || len(op.Spec.Targets) != 2 || len(op.Spec.LeftOut) != 1 || op.Spec.LeftOut[0].DisplayName != "db-agent" {
		t.Fatalf("submit = %+v, %v", op, err)
	}
	// The names stay with the run.
	stored, err := f.service.GetOperation(ctx, f.reader, op.ID)
	if err != nil || len(stored.Spec.LeftOut) != 1 || stored.Spec.LeftOut[0].Reason != resource.LeftOutAgent {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
}

func TestAChangeOfWhatIsLeftOutIsAChangeOfTheTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	_, agent := mixedHosts(t, f)
	split, err := f.service.PreviewRun(ctx, f.operator, everyHost, resource.TaskExecRun)
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.service.GetHost(ctx, f.reader, agent)
	if err != nil {
		t.Fatal(err)
	}
	// A second agent host appears after the preview: nobody saw it named.
	if _, err := f.service.CreateHost(ctx, f.owner, "db-agent-2", nil, resource.HostSpec{Presence: resource.PresenceManaged,
		AccessProfileID: first.Spec.AccessProfileID}); err != nil {
		t.Fatal(err)
	}
	skip := run("uptime")
	skip.SkipUnsupported = true
	if _, err := f.service.SubmitOperationForRule(ctx, f.operator, everyHost, split.TargetsHash, skip); !errors.Is(err, resource.ErrTargetsChanged) {
		t.Fatalf("submit after a change = %v", err)
	}
}

func TestLeavingHostsOutDoesNotPassOtherRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	_, agent := mixedHosts(t, f)
	skip := run("uptime")
	skip.SkipUnsupported = true

	only := domain.TargetRule{Include: []string{string(agent)}}
	split, err := f.service.PreviewRun(ctx, f.operator, only, resource.TaskExecRun)
	if err != nil || len(split.Matched) != 0 {
		t.Fatalf("preview = %+v, %v", split, err)
	}
	if _, err := f.service.SubmitOperationForRule(ctx, f.operator, only, split.TargetsHash, skip); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("a run with no host left = %v", err)
	}
	if _, err := f.service.SubmitOperationForRule(ctx, f.reader, everyHost, "x", skip); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader = %v", err)
	}
	// A host that nothing reaches is a fault, not a host to pass over.
	if _, err := f.service.CreateHost(ctx, f.owner, "unbound", nil, resource.HostSpec{Presence: resource.PresenceManaged}); err != nil {
		t.Fatal(err)
	}
	split, err = f.service.PreviewRun(ctx, f.operator, everyHost, resource.TaskExecRun)
	if err != nil || len(split.LeftOut) != 1 {
		t.Fatalf("preview = %+v, %v", split, err)
	}
	if _, err := f.service.SubmitOperationForRule(ctx, f.operator, everyHost, split.TargetsHash, skip); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("a host without an access entry = %v", err)
	}
}

func TestTemplateRunLeavesOutOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	mixedHosts(t, f)
	if _, err := f.service.CreateRunTemplate(ctx, f.operator, "greet", echoTemplate()); err != nil {
		t.Fatal(err)
	}
	request := TemplateRunRequest{Template: TemplateRun{Ref: "greet", Values: map[string]string{"word": "world"}}, Targets: &everyHost}
	if _, err := f.service.SubmitFromTemplate(ctx, f.operator, request); err == nil {
		t.Fatal("a template run left a host out silently")
	}
	split, err := f.service.PreviewRun(ctx, f.operator, everyHost, resource.TaskExecRun)
	if err != nil {
		t.Fatal(err)
	}
	request.SkipUnsupported, request.ExpectTargetsHash = true, split.TargetsHash
	op, err := f.service.SubmitFromTemplate(ctx, f.operator, request)
	if err != nil || len(op.Spec.Targets) != 2 || len(op.Spec.LeftOut) != 1 {
		t.Fatalf("template run = %+v, %v", op, err)
	}
}

func TestScheduleNeverLeavesAHostOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFiringFixture(t, 2)
	spec := resource.ScheduleSpec{Timetable: resource.ScheduleTimetable{Cron: "0 * * * *"}, Targets: &everyHost, MaxTargets: 10,
		Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}
	schedule := f.create(t, f.operator, "hourly", spec)
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateHost(ctx, f.owner, "db-agent", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID}); err != nil {
		t.Fatal(err)
	}
	firing := f.fire(t, schedule.ID, time.Second)
	if f.operationCount(t) != 0 || firing.OperationID != "" {
		t.Fatalf("a firing ran with a host left out: %+v", firing)
	}
	if _, err := f.service.CreateSchedule(ctx, f.operator, "second", spec, ""); err == nil {
		t.Fatal("a schedule was stored for a host that cannot run programs")
	}
}

// A token limited to some environments must not learn the hosts of others from
// what a run left out (ADR-111 §5).
func TestLeftOutHostsOfOtherEnvironmentsStayHidden(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.CreateHostInEnvironment(ctx, f.owner, f.production.ID, "prod-agent", nil,
		resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID}); err != nil {
		t.Fatal(err)
	}
	// Staging alone runs; the agent host of production is what is left out.
	rule := domain.TargetRule{Include: []string{"staging-1", "prod-agent"}}
	split, err := f.service.PreviewRun(ctx, f.owner, rule, resource.TaskExecRun)
	if err != nil || len(split.LeftOut) != 1 {
		t.Fatalf("preview = %+v, %v", split, err)
	}
	skip := run("uptime")
	skip.SkipUnsupported = true
	op, err := f.service.SubmitOperationForRule(ctx, f.owner, rule, split.TargetsHash, skip)
	if err != nil {
		t.Fatal(err)
	}
	token := f.owner
	token.APITokenID = 9
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	got, err := f.service.GetOperation(ctx, token, op.ID)
	if err != nil || len(got.Spec.LeftOut) != 0 {
		t.Fatalf("limited token = %+v, %v", got.Spec.LeftOut, err)
	}
	if full, err := f.service.GetOperation(ctx, f.owner, op.ID); err != nil || len(full.Spec.LeftOut) != 1 {
		t.Fatalf("owner = %+v, %v", full.Spec.LeftOut, err)
	}
	// The same token sees what it may: a host of its own environment.
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator, f.production.ID: domain.RoleReader}
	if seen, err := f.service.GetOperation(ctx, token, op.ID); err != nil || len(seen.Spec.LeftOut) != 1 {
		t.Fatalf("token that sees production = %+v, %v", seen.Spec.LeftOut, err)
	}
	// One query for all of them, beside the one for the targets.
	counting := countingHosts{HostStore: f.service.OperationService.scope.hosts, one: new(atomic.Int64), many: new(atomic.Int64)}
	f.service.OperationService.scope.hosts = counting
	if _, err := f.service.GetOperation(ctx, token, op.ID); err != nil || counting.one.Load() != 0 || counting.many.Load() != 2 {
		t.Fatalf("%d reads of one host, %d of many, %v", counting.one.Load(), counting.many.Load(), err)
	}
	f.service.OperationService.scope.hosts = counting.HostStore
	// Somebody who may not run in the environment of a left-out host may not
	// leave it out either.
	if _, err := f.service.SubmitOperationForRule(ctx, f.member, rule, split.TargetsHash, skip); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("member without production = %v", err)
	}
}

// oneAgentProfile answers for the access entry of an agent, whatever is asked.
type oneAgentProfile struct {
	resource.AccessProfileRepository
}

func (oneAgentProfile) GetAccessProfile(_ context.Context, _ domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	return &resource.AccessProfile{ID: id, CurrentRevision: 1}, nil
}

func (oneAgentProfile) GetAccessProfileRevision(context.Context, domain.WorkspaceID, resource.ID, uint64) (*resource.AccessProfileRevision, error) {
	return &resource.AccessProfileRevision{Spec: resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}}, nil
}

// A run keeps the names of what it left out, so there is a most of them. More
// is refused with the number, never cut off.
func TestARunLeavesOutABoundedNumberOfHosts(t *testing.T) {
	t.Parallel()
	set := func(n int) *resource.HostTargetSet {
		hosts := make([]resource.Host, n)
		for i := range hosts {
			hosts[i].Metadata.ID = resource.ID(fmt.Sprintf("host-%d", i))
			hosts[i].Spec = resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: "agents"}
		}
		return &resource.HostTargetSet{Matched: hosts}
	}
	most := set(resource.MaxLeftOutHosts)
	if err := leaveOutHosts(context.Background(), oneAgentProfile{}, 1, most); err != nil || len(most.LeftOut) != resource.MaxLeftOutHosts {
		t.Fatalf("the most = %d, %v", len(most.LeftOut), err)
	}
	more := set(resource.MaxLeftOutHosts + 1)
	if err := leaveOutHosts(context.Background(), oneAgentProfile{}, 1, more); !errors.Is(err, domain.ErrInvalidInput) || len(more.LeftOut) != 0 {
		t.Fatalf("one more = %d, %v", len(more.LeftOut), err)
	}
}
