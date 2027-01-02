package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// requestFixture is a workspace where people can ask an owner for a command:
// f.reader may only look, and f.member is operator in staging.
type requestFixture struct {
	*envFixture
	t *testing.T
}

func newRequestFixture(t *testing.T) *requestFixture {
	t.Helper()
	f := &requestFixture{envFixture: newStoredEnvFixture(t), t: t}
	f.allow(true)
	return f
}

func onRequests(t *testing.T, test func(t *testing.T, f *requestFixture)) {
	onEngines(t, func(t *testing.T, managed *managedFixture) {
		f := &requestFixture{envFixture: newEnvFixtureOn(t, managed), t: t}
		setDependency(t, f.service, "memberRoles", f.stores.Users)
		f.setRole(f.staging, domain.RoleOperator)
		f.allow(true)
		test(t, f)
	})
}

func (f *requestFixture) allow(on bool) {
	setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, Requests: on})
}

// setRole stores the member's role in an environment; "" clears it.
func (f *requestFixture) setRole(environment *domain.Environment, role domain.Role) {
	f.t.Helper()
	ctx := context.Background()
	var err error
	if role == "" {
		err = f.stores.Users.ClearMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, environment.ID)
	} else {
		err = f.stores.Users.SetMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, environment.ID, role)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func asked(argv ...string) TaskRequest {
	request := run(argv...)
	request.AskApproval, request.Reason = true, "the disk is full"
	return request
}

func (f *requestFixture) ask(who domain.Principal, hosts ...resource.ID) *resource.Operation {
	f.t.Helper()
	op, err := f.service.SubmitOperation(context.Background(), who, hosts, asked("df", "-h"))
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		f.t.Fatalf("ask = %+v, %v", op, err)
	}
	return op
}

func (f *requestFixture) get(who domain.Principal, id resource.ID) *resource.Operation {
	f.t.Helper()
	op, err := f.service.GetOperation(context.Background(), who, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return op
}

// roleReason is what the owner reads first, or nil.
func (f *requestFixture) roleReason(id resource.ID) []string {
	f.t.Helper()
	reasons := f.get(f.owner, id).Spec.ApprovalReasons
	for i, reason := range reasons {
		if reason.Code == resource.ApprovalForRole {
			if i != 0 {
				f.t.Errorf("the reason role stands at %d of %+v", i, reasons)
			}
			return reason.Environments
		}
	}
	return nil
}

func (f *requestFixture) approve(id resource.ID, told ...string) error {
	_, err := f.service.ApproveOperation(context.Background(), f.owner, id, told...)
	return err
}

func (f *requestFixture) state(id resource.ID) resource.OperationState {
	return f.get(f.owner, id).Status.State
}

// ADR-139 §1, §5, §6, §7: a reader asks, an owner is told and decides, and the
// reader sees what they wrote and no output.
func TestAReaderAsksAndAnOwnerStarts(t *testing.T) {
	t.Parallel()
	onRequests(t, func(t *testing.T, f *requestFixture) {
		ctx := context.Background()
		setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, Requests: true, Programs: []string{"df"}})
		op := f.ask(f.reader, f.productionHost)
		if !op.Requested || len(queuedIDs(t, f.managedFixture)) != 0 {
			t.Fatalf("a request = %+v, queued %v", op, queuedIDs(t, f.managedFixture))
		}
		own := func(what string, op *resource.Operation) {
			t.Helper()
			if !slices.Equal(op.Spec.Task.Argv(), []string{"df", "-h"}) || op.Spec.Reason != "the disk is full" {
				t.Errorf("%s: the author reads %q because %q", what, op.Spec.Task.Argv(), op.Spec.Reason)
			}
			// The rule that would hold it names a program, which is not for them.
			if len(op.Spec.ApprovalReasons) != 1 || op.Spec.ApprovalReasons[0].Code != resource.ApprovalAsked {
				t.Errorf("%s: the author reads the reasons %+v", what, op.Spec.ApprovalReasons)
			}
		}
		own("submit", op)
		own("get", f.get(f.reader, op.ID))

		seen := f.get(f.owner, op.ID)
		codes := []string{}
		for _, reason := range seen.Spec.ApprovalReasons {
			codes = append(codes, reason.Code)
		}
		if !slices.Equal(codes, []string{resource.ApprovalForRole, resource.ApprovalForProgram, resource.ApprovalAsked}) ||
			!slices.Equal(seen.Spec.ApprovalReasons[0].Environments, []string{"production"}) {
			t.Fatalf("the owner reads %+v", seen.Spec.ApprovalReasons)
		}
		if stored, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, op.ID); err != nil || len(stored.Spec.ApprovalReasons) != 2 || !stored.Requested {
			t.Fatalf("stored = %+v, %v; the reason role is worked out, not stored", stored, err)
		}
		created := auditActions(t, f.managedFixture, domain.AuditOperationCreated)
		if got := created[len(created)-1].Details["role_missing_in"]; got != "production" {
			t.Errorf("the creation is recorded with role_missing_in %q", got)
		}

		// Others who may only look read nothing of it, and neither does a token.
		other := f.reader
		other.UserID = f.operator.UserID
		for what, who := range map[string]domain.Principal{"another reader": other, "the author's API token": tokenOf(f.reader)} {
			if got := f.get(who, op.ID); len(got.Spec.Task.Argv()) != 0 || got.Spec.Reason != "" {
				t.Errorf("%s reads %q, %q", what, got.Spec.Task.Argv(), got.Spec.Reason)
			}
		}

		if err := f.approve(op.ID, "production"); err != nil {
			t.Fatal(err)
		}
		if !queuedIDs(t, f.managedFixture)[op.ID] {
			t.Fatal("the approved request is not queued")
		}
		approved := auditActions(t, f.managedFixture, domain.AuditOperationApproved)
		if len(approved) != 1 || approved[0].Details["role_missing_in"] != "production" {
			t.Errorf("the approval is recorded as %+v", approved)
		}

		finishObserve(t, f.managedFixture, op.ID, func(resource.ID) (resource.TargetState, resource.TargetResult) {
			exit := 1
			return resource.TargetFailed, resource.TargetResult{ExitCode: &exit, Stdout: "secret output", Stderr: "secret error"}
		})
		done := f.get(f.reader, op.ID)
		own("after the run", done)
		if result := done.Status.Targets[0].Result; result == nil || result.Stdout != "" || result.Stderr != "" || result.ExitCode == nil || *result.ExitCode != 1 {
			t.Errorf("the author reads the result %+v, want the exit code and no output", result)
		}
		if done.Status.Approval == nil || done.Status.Approval.DecidedByUserID != f.owner.UserID {
			t.Errorf("the author does not read who decided: %+v", done.Status.Approval)
		}
		if _, err := f.service.TargetOutput(ctx, f.reader, op.ID, f.productionHost, resource.StreamStdout, 0); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("output for the author = %v", err)
		}
		if _, err := f.service.ExportOperation(ctx, f.reader, op.ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("export for the author = %v", err)
		}
		followed, err := f.service.FollowOperation(ctx, f.reader, op.ID)
		if err != nil || followed.ShowsOutput || followed.Operation.Status.Targets[0].Result.Stdout != "" {
			t.Errorf("followed = %+v, %v", followed, err)
		}

		// Lists name it to the author and to nobody else who may only look.
		for _, tc := range []struct {
			who   domain.Principal
			title string
		}{{f.reader, "df -h"}, {other, ""}, {tokenOf(f.reader), ""}, {f.owner, "df -h"}} {
			page, err := f.service.ListOperations(ctx, tc.who, resource.OperationListFilter{Limit: 10})
			if err != nil || len(page.Items) != 1 || page.Items[0].Title != tc.title || !page.Items[0].Requested {
				t.Errorf("list for user %d, token %d = %+v, %v", tc.who.UserID, tc.who.APITokenID, page, err)
			}
		}

		// A new try is a new request, which says what it tries again.
		again := asked("df", "-h")
		again.RetryOf = op.ID
		next, err := f.service.SubmitOperation(ctx, f.reader, []resource.ID{f.productionHost}, again)
		if err != nil || next.Spec.RetryOf != op.ID || next.Status.State != resource.OperationPendingApproval {
			t.Errorf("a new try = %+v, %v", next, err)
		}
	})
}

// ADR-139 §1-§5: who cannot ask, and for what.
func TestWhatCannotBeAskedFor(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	if _, err := f.service.CreateRunTemplate(ctx, f.operator, "greet", echoTemplate()); err != nil {
		t.Fatal(err)
	}
	capability := TaskRequest{Task: resource.TaskSpec{Name: "runtime.info"}, Concurrency: 1, AskApproval: true}
	prepare := TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorPrepare}, Concurrency: 1, AskApproval: true}
	plain := run("uptime")
	submit := func(who domain.Principal, request TaskRequest) error {
		_, err := f.service.SubmitOperation(ctx, who, []resource.ID{f.productionHost}, request)
		return err
	}
	byRule := func(who domain.Principal, request TaskRequest) error {
		_, err := f.service.SubmitOperationForRule(ctx, who, domain.TargetRule{All: true}, "", request)
		return err
	}
	template := func(who domain.Principal, name string, ask bool) error {
		_, err := f.service.SubmitFromTemplate(ctx, who, TemplateRunRequest{Template: TemplateRun{Ref: name},
			HostIDs: []resource.ID{f.stagingHost, f.productionHost}, AskApproval: ask})
		return err
	}
	const wayOut, onlyCommands = "--ask-approval", "only a command can be asked for"
	for name, tc := range map[string]struct {
		err  error
		says string // "" : refused as if nobody could ask
	}{
		"without asking":                        {submit(f.reader, plain), wayOut},
		"without asking, by rule":               {byRule(f.reader, plain), wayOut},
		"without asking, one host missing":      {byRule(f.member, plain), wayOut},
		"another task":                          {submit(f.reader, capability), onlyCommands},
		"a preparation":                         {submit(f.reader, prepare), onlyCommands},
		"a template":                            {template(f.reader, "greet", true), onlyCommands},
		"a template, without asking":            {template(f.reader, "greet", false), onlyCommands},
		"a template, one host missing":          {template(f.member, "greet", true), onlyCommands},
		"a reader's API token":                  {submit(tokenOf(f.reader), asked("uptime")), ""},
		"a reader's API token, by rule":         {byRule(tokenOf(f.reader), asked("uptime")), ""},
		"a reader's API token, without asking":  {submit(tokenOf(f.reader), plain), ""},
		"somebody without a role":               {submit(domain.Principal{UserID: 9, WorkspaceID: 1}, asked("uptime")), ""},
		"a limited token, one environment less": {byRule(storedToken(t, f.envFixture, f.operator, "limited", "", "staging"), asked("uptime")), "nothing"},
	} {
		if tc.says == "nothing" {
			// Its other environments do not exist for it, so the rule matches
			// only staging, where it may run.
			if tc.err != nil {
				t.Errorf("%s = %v", name, tc.err)
			}
			continue
		}
		if !errors.Is(tc.err, domain.ErrPermissionDenied) {
			t.Errorf("%s = %v, want permission denied", name, tc.err)
			continue
		}
		if got := errors.Is(tc.err, domain.ErrRunNotGranted); got != (tc.says != "") || !strings.Contains(tc.err.Error(), tc.says) {
			t.Errorf("%s = %q, want it to say %q", name, tc.err, tc.says)
		}
	}
	// The refusal does not tell whether the template exists.
	if there, not := template(f.member, "greet", true).Error(), template(f.member, "nothing-of-the-kind", true).Error(); there != not {
		t.Errorf("a template that exists = %q, one that does not = %q", there, not)
	}

	// A command that an owner could not read.
	for name, argv := range map[string][]string{"too long": {"echo", strings.Repeat("a", domain.MaxRunRequestBytes)}, "turns the direction": {"echo", "a\u202eb"},
		"no width": {"echo", "a\u200bb"}, "another space": {"echo", "a\u00a0b"}} {
		if err := submit(f.reader, asked(argv...)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		}
		// The operator may still send it, as today.
		if err := submit(f.operator, asked(argv...)); err != nil {
			t.Errorf("%s, by an operator = %v", name, err)
		}
	}
	if err := submit(f.reader, asked("echo", strings.Repeat("a", domain.MaxRunRequestBytes-len("echo ")))); err != nil {
		t.Errorf("a command of exactly the limit = %v", err)
	}

	// What the server refuses to an operator cannot be asked for, and the answer
	// lists nothing that is allowed.
	f.execution.Store(&domain.ExecutionPolicy{Enabled: true, Programs: map[string][]domain.ArgTemplate{}})
	if err := submit(f.reader, asked("uptime")); !errors.Is(err, domain.ErrExecutionNotAllowed) || strings.Contains(err.Error(), "list") {
		t.Errorf("a program that is not allowed = %v", err)
	}
	f.execution.Store(&domain.ExecutionPolicy{Enabled: true, AllowAny: true})

	// Nobody else could say yes.
	if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.reader.UserID, domain.RoleOwner, 0); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Users.RemoveWorkspaceMember(ctx, f.owner.WorkspaceID, f.owner.UserID); err != nil {
		t.Fatal(err)
	}
	if err := submit(f.reader, asked("uptime")); !errors.Is(err, resource.ErrNobodyCanApprove) {
		t.Errorf("with no other owner = %v", err)
	}
}

// ADR-139 §2: off until it is turned on, and off again while one waits.
func TestRequestsAreOffUnlessTurnedOn(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	waiting, rejected := f.ask(f.reader, f.productionHost), f.ask(f.reader, f.productionHost)
	f.allow(false)
	for name, who := range map[string]domain.Principal{"a reader": f.reader, "operator in staging": f.member} {
		_, err := f.service.SubmitOperation(ctx, who, []resource.ID{f.stagingHost, f.productionHost}, asked("uptime"))
		if !errors.Is(err, domain.ErrPermissionDenied) || errors.Is(err, domain.ErrRunNotGranted) {
			t.Errorf("%s = %v, want the refusal there always was", name, err)
		}
		if forecast, err := f.service.ForecastRun(ctx, who, f.hosts(f.productionHost), RunPreview{Task: run("uptime").Task}); forecast != nil || err != nil {
			t.Errorf("forecast for %s = %+v, %v", name, forecast, err)
		}
	}
	// What was asked while it was on can still be read and decided.
	if f.get(f.reader, waiting.ID).Spec.Reason == "" || !slices.Equal(f.roleReason(waiting.ID), []string{"production"}) {
		t.Error("the waiting request reads differently now")
	}
	if err := f.approve(waiting.ID); !errors.Is(err, resource.ErrAuthorRoleMissing) {
		t.Errorf("approve without the environments = %v", err)
	}
	if err := f.approve(waiting.ID, "production"); err != nil {
		t.Errorf("approve = %v", err)
	}
	if _, err := f.service.RejectOperation(ctx, f.owner, rejected.ID); err != nil {
		t.Errorf("reject = %v", err)
	}
}

func (f *requestFixture) hosts(ids ...resource.ID) []resource.Host {
	f.t.Helper()
	hosts := make([]resource.Host, len(ids))
	for i, id := range ids {
		host, err := f.service.GetHost(context.Background(), f.owner, id)
		if err != nil {
			f.t.Fatal(err)
		}
		hosts[i] = *host
	}
	return hosts
}

// ADR-139 §4: one host without the right makes the whole run a request.
func TestOneMissingRoleHoldsTheWholeRun(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	op := f.ask(f.member, f.stagingHost, f.productionHost)
	if !op.Requested || len(op.Spec.Targets) != 2 || !slices.Equal(f.roleReason(op.ID), []string{"production"}) {
		t.Fatalf("one host missing = %+v", op)
	}
	// By rule, and with the preview held: the same.
	set, err := f.service.PreviewTargets(ctx, f.member, domain.TargetRule{All: true})
	if err != nil {
		t.Fatal(err)
	}
	byRule, err := f.service.SubmitOperationForRule(ctx, f.member, domain.TargetRule{All: true}, set.TargetsHash, asked("uptime"))
	if err != nil || !byRule.Requested || len(byRule.Spec.Targets) != 3 || !slices.Equal(f.roleReason(byRule.ID), []string{"default", "production"}) {
		t.Fatalf("by rule = %+v, %v", byRule, err)
	}
	if _, err := f.service.SubmitOperationForRule(ctx, f.member, domain.TargetRule{All: true}, "another", asked("uptime")); !errors.Is(err, resource.ErrTargetsChanged) {
		t.Errorf("changed targets = %v", err)
	}
	// With the role everywhere the run goes, nothing changes.
	held := f.ask(f.member, f.stagingHost)
	if held.Requested || f.roleReason(held.ID) != nil {
		t.Errorf("an operator who asks by choice = %+v", held)
	}
	started, err := f.service.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost}, run("uptime"))
	if err != nil || started.Status.State != resource.OperationQueued {
		t.Errorf("an operator's run = %+v, %v", started, err)
	}
	if _, err := f.service.SubmitFromTemplate(ctx, f.member, TemplateRunRequest{Template: TemplateRun{Ref: "none"}, HostIDs: []resource.ID{f.stagingHost}}); !errors.Is(err, resource.ErrRunTemplateNotFound) {
		t.Errorf("a template where the role is there = %v", err)
	}
}

// ADR-139 §5, §6: the right is worked out when the run is shown and when it is
// approved, for every command that waits.
func TestALostRoleIsToldBeforeTheApproval(t *testing.T) {
	t.Parallel()
	onRequests(t, func(t *testing.T, f *requestFixture) {
		ctx := context.Background()
		missing := func(err error, name string) {
			t.Helper()
			if !errors.Is(err, resource.ErrAuthorRoleMissing) || !strings.Contains(err.Error(), name) {
				t.Errorf("approve = %v, want it to name %s", err, name)
			}
		}
		// Lost before the owner looked: the reason is there, and naming it is enough.
		first := f.ask(f.member, f.stagingHost)
		second := f.ask(f.member, f.stagingHost)
		if f.roleReason(first.ID) != nil {
			t.Error("the reason role stands on a run whose author may run it")
		}
		f.setRole(f.staging, "")
		if got := f.roleReason(first.ID); !slices.Equal(got, []string{"staging"}) {
			t.Fatalf("after the role was lost the owner reads %v", got)
		}
		missing(f.approve(first.ID), "staging") // an older client sends nothing
		missing(f.approve(first.ID, "production"), "staging")
		expires := f.get(f.owner, first.ID).Status.Approval.ExpiresAt
		if f.state(first.ID) != resource.OperationPendingApproval || len(queuedIDs(t, f.managedFixture)) != 0 {
			t.Fatal("a refused approval started it")
		}
		if err := f.approve(first.ID, "staging"); err != nil {
			t.Fatalf("approve knowing it = %v", err)
		}
		if got := f.get(f.owner, first.ID).Status.Approval.ExpiresAt; !got.Equal(expires) {
			t.Errorf("the time limit moved from %s to %s", expires, got)
		}

		// Given back after the owner was shown that it is missing: it counts.
		f.setRole(f.staging, domain.RoleOperator)
		if err := f.approve(second.ID, "staging"); err != nil {
			t.Errorf("approve after the role came back = %v", err)
		}

		// A host moved after the owner looked: refused once, then shown.
		moved := f.ask(f.member, f.stagingHost)
		if f.roleReason(moved.ID) != nil {
			t.Fatal("there is a reason role already")
		}
		moveToProduction(t, f.envFixture, f.stagingHost)
		missing(f.approve(moved.ID), "production")
		if got := f.roleReason(moved.ID); !slices.Equal(got, []string{"production"}) {
			t.Errorf("after the move the owner reads %v", got)
		}
		if err := f.approve(moved.ID, "production"); err != nil {
			t.Error(err)
		}

		// A run that a rule holds, of an operator who became a reader.
		setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, MinTargets: 1})
		held, err := f.service.SubmitOperation(ctx, f.operator, []resource.ID{f.productionHost, f.stagingHost}, run("uptime"))
		if err != nil || held.Status.State != resource.OperationPendingApproval || held.Requested {
			t.Fatalf("held = %+v, %v", held, err)
		}
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.operator.UserID, domain.RoleReader, 0); err != nil {
			t.Fatal(err)
		}
		missing(f.approve(held.ID), "production")
		if err := f.approve(held.ID, f.roleReason(held.ID)...); err != nil {
			t.Error(err)
		}
	})
}

// ADR-139 §6: a plan that waits is a run like any other. Only a config apply has
// its own, stricter check (checkApplyApproval).
func TestALostRoleHoldsAWaitingPlan(t *testing.T) {
	t.Parallel()
	onRequests(t, func(t *testing.T, f *requestFixture) {
		ctx := context.Background()
		assign(t, f.managedFixture, "motd", domain.TargetRule{All: true}, "motd")
		setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, Programs: []string{agentv1.TaskConfigObserve}})
		plan, err := f.service.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatal(err)
		}
		id := plan.Hosts[0].OperationID
		if state := f.state(id); state != resource.OperationPendingApproval {
			t.Fatalf("the plan is %s, want it to wait", state)
		}
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.operator.UserID, domain.RoleReader, 0); err != nil {
			t.Fatal(err)
		}
		shown := f.roleReason(id)
		if len(shown) == 0 {
			t.Fatal("the owner does not read where the role is missing")
		}
		if err := f.approve(id); !errors.Is(err, resource.ErrAuthorRoleMissing) {
			t.Errorf("approve without naming %v = %v", shown, err)
		}
		if state := f.state(id); state != resource.OperationPendingApproval {
			t.Errorf("after the refusal the plan is %s", state)
		}
		if err := f.approve(id, shown...); err != nil {
			t.Errorf("approve naming %v = %v", shown, err)
		}
	})
}

// ADR-139 §6: the limits of a token count for its runs, and a run for owners
// needs an author who is one.
func TestTheTokenAndTheOwnerRoleOfAWaitingRun(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, MinTargets: 1})
	token := storedToken(t, f.envFixture, f.operator, "ci", "")
	both := []resource.ID{f.stagingHost, f.productionHost}
	op, err := f.service.SubmitOperation(ctx, token, both, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	limited := storedToken(t, f.envFixture, f.operator, "limited-ci", "", "staging")
	narrow, err := f.service.SubmitOperation(ctx, limited, []resource.ID{f.stagingHost, f.stagingHost}[:1], TaskRequest{Task: run("uptime").Task, Concurrency: 1, AskApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	if f.roleReason(op.ID) != nil || f.roleReason(narrow.ID) != nil {
		t.Fatal("a good token may not run where it ran")
	}
	moveToProduction(t, f.envFixture, f.stagingHost)
	if got := f.roleReason(narrow.ID); !slices.Equal(got, []string{"production"}) {
		t.Errorf("a token limited to staging, its host moved = %v", got)
	}
	if err := f.stores.Access.RevokeAPIToken(ctx, token.APITokenID, token.UserID, token.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if got := f.roleReason(op.ID); !slices.Equal(got, []string{"production"}) {
		t.Errorf("a revoked token = %v, want every environment of the run", got)
	}
	if err := f.approve(op.ID); !errors.Is(err, resource.ErrAuthorRoleMissing) {
		t.Errorf("approve for a revoked token = %v", err)
	}
	if err := f.approve(op.ID, "production"); err != nil {
		t.Errorf("approve knowing it = %v", err)
	}

	// An owner's preparation, and an owner no longer.
	second, err := f.stores.Users.CreateUser(ctx, "second", "", "hash")
	if err != nil {
		t.Fatal(err)
	}
	setRole := func(role domain.Role) {
		t.Helper()
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, second.ID, role, 0); err != nil {
			t.Fatal(err)
		}
	}
	setRole(domain.RoleOwner)
	stored, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, narrow.ID)
	if err != nil {
		t.Fatal(err)
	}
	prepared := *stored
	prepared.CreatedBy = resource.ActorRef{UserID: second.ID}
	prepared.Spec.Task = resource.TaskSpec{Name: resource.TaskExecutorPrepare}
	now := time.Now()
	if err := f.service.checkAuthor(ctx, &prepared, nil, now); err != nil {
		t.Errorf("an owner's preparation = %v", err)
	}
	setRole(domain.RoleOperator)
	if err := f.service.checkAuthor(ctx, &prepared, []string{"production", "staging"}, now); !errors.Is(err, resource.ErrAuthorNotOwner) {
		t.Errorf("of an owner who is one no longer = %v", err)
	}
}

// A run that waited already when its author was removed by an older version, or
// at the same moment, is cancelled by the approval.
func TestAnApprovalCancelsARunWithoutAuthor(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	op := f.ask(f.reader, f.productionHost)
	if _, err := f.stores.DB.ExecContext(context.Background(), `DELETE FROM workspace_memberships WHERE user_id = ?`, f.reader.UserID); err != nil {
		t.Fatal(err)
	}
	if got := f.roleReason(op.ID); !slices.Equal(got, []string{"production"}) {
		t.Errorf("the owner reads %v", got)
	}
	if err := f.approve(op.ID, "production"); !errors.Is(err, resource.ErrAuthorGone) {
		t.Fatalf("approve = %v", err)
	}
	if f.state(op.ID) != resource.OperationCancelled {
		t.Errorf("the run is %s", f.state(op.ID))
	}
}

// Without a way to look up the author nothing is approved.
func TestAnApprovalNeedsToKnowTheAuthor(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	op := f.ask(f.reader, f.productionHost)
	setDependency(t, f.service, "identities", nil)
	if err := f.approve(op.ID, "production"); err == nil {
		t.Fatal("approved")
	}
	setDependency(t, f.service, "identities", f.stores.Access)
	if f.state(op.ID) != resource.OperationPendingApproval {
		t.Errorf("the run is %s", f.state(op.ID))
	}
}

// ADR-139 §7: the author cancels what they asked for.
func TestTheAuthorCancelsTheirRequest(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	op, running := f.ask(f.reader, f.productionHost), f.ask(f.reader, f.productionHost)
	mine, err := f.service.SubmitOperation(ctx, f.operator, []resource.ID{f.productionHost}, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	other := f.reader
	other.UserID = f.member.UserID + 1000
	for name, tc := range map[string]struct {
		who domain.Principal
		id  resource.ID
	}{"another reader": {other, op.ID}, "the author's API token": {tokenOf(f.reader), op.ID}, "somebody else's run": {f.reader, mine.ID},
		"a run that is not there": {f.reader, "00000000-0000-4000-8000-000000000000"}} {
		if _, err := f.service.CancelOperation(ctx, tc.who, tc.id); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s = %v", name, err)
		}
	}
	f.allow(false) // the right to cancel does not hang on the setting
	cancelled, err := f.service.CancelOperation(ctx, f.reader, op.ID)
	if err != nil || cancelled.Status.State != resource.OperationCancelled || len(cancelled.Spec.Task.Argv()) == 0 {
		t.Errorf("cancel = %+v, %v", cancelled, err)
	}
	if err := f.approve(running.ID, "production"); err != nil {
		t.Fatal(err)
	}
	if stopped, err := f.service.CancelOperation(ctx, f.reader, running.ID); err != nil || !stopped.Status.CancelAsked {
		t.Errorf("cancel after the approval = %+v, %v", stopped, err)
	}
}

// ADR-139 §8: both limits, counted for one person.
func TestRequestLimits(t *testing.T) {
	t.Parallel()
	onRequests(t, func(t *testing.T, f *requestFixture) {
		ctx := context.Background()
		submit := func(who domain.Principal) (*resource.Operation, error) {
			return f.service.SubmitOperation(ctx, who, []resource.ID{f.productionHost}, asked("uptime"))
		}
		type answer struct {
			op  *resource.Operation
			err error
		}
		// Many at once: exactly the limit gets through.
		answers := make(chan answer)
		const tries = domain.MaxWaitingRunRequests + 3
		for range tries {
			go func() {
				op, err := submit(f.reader)
				answers <- answer{op, err}
			}()
		}
		var waiting []resource.ID
		for range tries {
			got := <-answers
			switch {
			case got.err == nil:
				waiting = append(waiting, got.op.ID)
			case !errors.Is(got.err, domain.ErrRunRequestLimit):
				t.Errorf("one too many = %v", got.err)
			}
		}
		if len(waiting) != domain.MaxWaitingRunRequests {
			t.Fatalf("%d requests wait, want %d", len(waiting), domain.MaxWaitingRunRequests)
		}
		// Neither another person nor somebody who may run is held by it.
		if _, err := submit(f.operator); err != nil {
			t.Errorf("an operator who asks by choice = %v", err)
		}
		second, err := f.stores.Users.CreateUser(ctx, "second-reader", "", "hash")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := submit(domain.Principal{UserID: second.ID, WorkspaceID: second.WorkspaceID, Role: domain.RoleReader}); err != nil {
			t.Errorf("another reader = %v", err)
		}
		// A decided one makes room, until the day's number is reached.
		asked := len(waiting)
		for ; asked < domain.MaxRunRequests; asked++ {
			if _, err := f.service.RejectOperation(ctx, f.owner, waiting[0]); err != nil {
				t.Fatal(err)
			}
			op, err := submit(f.reader)
			if err != nil {
				t.Fatalf("request %d = %v", asked+1, err)
			}
			waiting = append(waiting[1:], op.ID)
		}
		if _, err := f.service.RejectOperation(ctx, f.owner, waiting[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := submit(f.reader); !errors.Is(err, domain.ErrRunRequestLimit) || !strings.Contains(err.Error(), "24 hours") {
			t.Errorf("request %d of the day = %v", asked+1, err)
		}
	})
}

// A key gives back the request it made, and no second one.
func TestARequestWithAnIdempotencyKey(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	send := func(who domain.Principal, request TaskRequest) (*resource.Operation, error) {
		hosts := []resource.ID{f.productionHost}
		return f.service.SubmitIdempotent(ctx, who, "key-1", SubmitRequest{HostIDs: hosts, TaskRequest: request}, func(ctx context.Context) (*resource.Operation, error) {
			return f.service.SubmitOperation(ctx, who, hosts, request)
		})
	}
	first, err := send(f.reader, asked("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := send(f.reader, asked("uptime"))
	if err != nil || again.ID != first.ID || !slices.Equal(again.Spec.Task.Argv(), []string{"uptime"}) {
		t.Errorf("again = %+v, %v", again, err)
	}
	if _, err := send(tokenOf(f.reader), asked("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("with a token = %v", err)
	}
	if _, err := send(f.reader, run("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("without asking = %v", err)
	}
}

// ADR-139 §7: what the preview says to somebody who can only ask.
func TestForecastOfARequest(t *testing.T) {
	t.Parallel()
	f := newRequestFixture(t)
	ctx := context.Background()
	setRunApproval(f.service, domain.RunApprovalPolicy{TTL: time.Hour, Requests: true, Programs: []string{"uptime"}})
	forecast := func(who domain.Principal, run RunPreview) *resource.RunForecast {
		t.Helper()
		got, err := f.service.ForecastRun(ctx, who, f.hosts(f.stagingHost, f.productionHost), run)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	command := RunPreview{Task: run("uptime").Task}
	for name, tc := range map[string]struct {
		who   domain.Principal
		where []string
	}{"reader": {f.reader, []string{"production", "staging"}}, "operator in staging": {f.member, []string{"production"}}} {
		got := forecast(tc.who, command)
		if got == nil || !got.Allowed || !got.NeedsApproval || got.Approver != resource.ApproverOther || got.WaitSeconds != 3600 || len(got.Reasons) != 1 ||
			got.Reasons[0].Code != resource.ApprovalForRole || len(got.Reasons[0].Environments) != len(tc.where) {
			t.Errorf("%s = %+v, want only that an owner decides", name, got)
		}
	}
	if got := forecast(tokenOf(f.reader), command); got != nil {
		t.Errorf("an API token = %+v", got)
	}
	if got := forecast(f.reader, RunPreview{Template: &TemplateRun{Ref: "nothing"}}); got != nil {
		t.Errorf("a template = %+v", got)
	}
	if got := forecast(f.reader, RunPreview{Task: run("echo", "a\u200bb").Task}); got == nil || got.Allowed || got.Refusal == "" {
		t.Errorf("a hidden character = %+v", got)
	}
	f.execution.Store(&domain.ExecutionPolicy{Enabled: true, Programs: map[string][]domain.ArgTemplate{}})
	if got := forecast(f.reader, command); got == nil || got.Allowed || got.Refusal == "" || strings.Contains(got.Refusal, "list") {
		t.Errorf("not allowed = %+v", got)
	}
}
