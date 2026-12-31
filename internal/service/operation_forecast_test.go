package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// forecast is what the preview says about a run on hosts, nil when it says nothing.
func forecast(t *testing.T, f *managedFixture, who domain.Principal, hosts []resource.ID, run RunPreview) *resource.RunForecast {
	t.Helper()
	got, err := tryForecast(f, who, hosts, run)
	if err != nil {
		t.Fatalf("forecast = %v", err)
	}
	return got
}

func tryForecast(f *managedFixture, who domain.Principal, hosts []resource.ID, run RunPreview) (*resource.RunForecast, error) {
	ctx := context.Background()
	rule := domain.TargetRule{}
	for _, id := range hosts {
		rule.Include = append(rule.Include, string(id))
	}
	set, err := f.service.PreviewRun(ctx, who, rule, run.TaskName())
	if err != nil {
		return nil, err
	}
	return f.service.ForecastRun(ctx, who, set.Matched, run)
}

func previewOf(argv ...string) RunPreview {
	return RunPreview{Task: resource.ExecTask(argv, false, 30)}
}

func codes(reasons []resource.ApprovalReason) []string {
	out := []string{}
	for _, reason := range reasons {
		out = append(out, reason.Code)
	}
	return out
}

// The preview and the submission ask one function, so they say the same.
func TestTheForecastSaysWhatTheSubmissionDoes(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 3)
		if _, err := f.service.CreateRunTemplate(ctx, f.owner, "restart", resource.RunTemplateSpec{Program: "reboot"}); err != nil {
			t.Fatal(err)
		}
		none := domain.RunApprovalPolicy{}
		program := domain.RunApprovalPolicy{Programs: []string{"reboot"}, TTL: 20 * time.Minute}
		count := domain.RunApprovalPolicy{MinTargets: 2}
		both := domain.RunApprovalPolicy{MinTargets: 2, Programs: []string{"reboot"}}
		for name, tc := range map[string]struct {
			policy domain.RunApprovalPolicy
			hosts  []resource.ID
			run    RunPreview
			want   []resource.ApprovalReason
		}{
			"no rule":              {none, hosts, previewOf("reboot"), nil},
			"program":              {program, hosts[:1], previewOf("/usr/sbin/reboot"), []resource.ApprovalReason{{Code: resource.ApprovalForProgram, Program: "reboot"}}},
			"program behind sudo":  {program, hosts[:1], previewOf("sudo", "-n", "reboot"), []resource.ApprovalReason{{Code: resource.ApprovalForProgram, Program: "reboot"}}},
			"program not known":    {program, hosts[:1], previewOf("sudo", "--unknown-flag", "x"), []resource.ApprovalReason{{Code: resource.ApprovalForHiddenProgram}}},
			"another program":      {program, hosts, previewOf("uptime"), nil},
			"host count":           {count, hosts, previewOf("uptime"), []resource.ApprovalReason{{Code: resource.ApprovalForHosts, MoreThan: 2}}},
			"few hosts":            {count, hosts[:2], previewOf("uptime"), nil},
			"program and count":    {both, hosts, previewOf("reboot"), []resource.ApprovalReason{{Code: resource.ApprovalForProgram, Program: "reboot"}, {Code: resource.ApprovalForHosts, MoreThan: 2}}},
			"template":             {program, hosts[:1], RunPreview{Template: &TemplateRun{Ref: "restart"}}, []resource.ApprovalReason{{Code: resource.ApprovalForProgram, Program: "reboot"}}},
			"template, no rule":    {none, hosts, RunPreview{Template: &TemplateRun{Ref: "restart"}}, nil},
			"template, host count": {count, hosts, RunPreview{Template: &TemplateRun{Ref: "restart"}}, []resource.ApprovalReason{{Code: resource.ApprovalForHosts, MoreThan: 2}}},
			"read-only task":       {count, hosts, RunPreview{Task: resource.TaskSpec{Name: resource.TaskExecutorLook}}, nil},
		} {
			t.Run(name, func(t *testing.T) {
				setRunApproval(f.service, tc.policy)
				said := forecast(t, f, f.owner, tc.hosts, tc.run)
				if said == nil || !said.Allowed || said.NeedsApproval != (len(tc.want) > 0) || !reflect.DeepEqual(said.Reasons, tc.want) {
					t.Fatalf("forecast = %+v, want reasons %+v", said, tc.want)
				}
				if want := int(f.service.approval.TTL.Seconds()); said.WaitSeconds != want {
					t.Errorf("waits %d seconds, want %d", said.WaitSeconds, want)
				}
				var op *resource.Operation
				var err error
				if tc.run.Template != nil {
					op, err = f.service.SubmitFromTemplate(ctx, f.owner, TemplateRunRequest{Template: *tc.run.Template, HostIDs: tc.hosts})
				} else {
					concurrency := 0
					if tc.run.Task.IsCommand() {
						concurrency = 1
					}
					op, err = f.service.SubmitOperation(ctx, f.owner, tc.hosts, TaskRequest{Task: tc.run.Task, Concurrency: concurrency})
				}
				if err != nil {
					t.Fatal(err)
				}
				if held := op.Status.State == resource.OperationPendingApproval; held != said.NeedsApproval {
					t.Fatalf("held = %v, the preview said %v", held, said.NeedsApproval)
				}
				stored, err := f.service.GetOperation(ctx, f.owner, op.ID)
				if err != nil || !reflect.DeepEqual(stored.Spec.ApprovalReasons, tc.want) {
					t.Fatalf("the run remembers %+v (%v), want %+v", stored.Spec.ApprovalReasons, err, tc.want)
				}
			})
		}
	})
}

// Only a preparation asks for approval by its kind; it has its own request, so
// the table above cannot submit it.
func TestAnElevationTaskAlwaysGivesItsReason(t *testing.T) {
	t.Parallel()
	task := resource.TaskSpec{Name: resource.TaskExecutorPrepare}
	if got := codes(task.ApprovalReasons(domain.RunApprovalPolicy{}, 1)); !reflect.DeepEqual(got, []string{resource.ApprovalForRoot}) {
		t.Fatalf("reasons = %v", got)
	}
	// Nobody can submit or preview it as a run.
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	if _, err := tryForecast(f, f.owner, hosts, RunPreview{Task: task}); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("forecast of an internal task = %v", err)
	}
}

func TestTheSubmissionDecidesNotThePreview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	if said := forecast(t, f, f.owner, hosts, previewOf("reboot")); said.NeedsApproval {
		t.Fatalf("no rule yet: %+v", said)
	}
	setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"reboot"}})
	op, err := f.service.SubmitOperation(ctx, f.owner, hosts, run("reboot"))
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		t.Fatalf("a rule that came in between was not followed: %v %+v", err, op)
	}
}

func TestTheForecastSaysWhoCanApprove(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		p := newPeople(t, f)
		hosts := approvalHosts(t, f, 1)
		setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"reboot"}})
		setDependency(t, f.service, "fresh", &freshFake{})
		approver := func(who domain.Principal) string {
			t.Helper()
			return forecast(t, f, who, hosts, previewOf("reboot")).Approver
		}
		p.alone()
		if got := approver(f.owner); got != resource.ApproverSelf {
			t.Errorf("the only owner: %q", got)
		}
		if got := approver(f.operator); got != resource.ApproverOther {
			t.Errorf("an operator beside one owner: %q", got)
		}
		// The owner set this account up, so they do not count as two people; as
		// the only owner they can still confirm with a code.
		ben := p.add(f.owner, "ben")
		if got := approver(ben); got != resource.ApproverOther {
			t.Errorf("an account the only owner set up: %q", got)
		}
		// An owner who was there until lately stops the only one for 7 days.
		p.exec(`UPDATE workspaces SET owner_lost_at = ?`, stored(time.Now()))
		if got := approver(f.owner); got != resource.ApproverNobody {
			t.Errorf("the only owner, just after another left: %q", got)
		}
		p.exec(`UPDATE workspaces SET owner_lost_at = NULL`)
		setDependency(t, f.service, "fresh", nil)
		if got := approver(f.owner); got != resource.ApproverNobody {
			t.Errorf("without codes: %q", got)
		}
		// A second owner whom the first one made does not count for 7 days, and
		// there is no longer an only one.
		p.raise(f.owner, ben, domain.RoleOwner)
		if got := approver(f.owner); got != resource.ApproverNobody {
			t.Errorf("beside an owner they made: %q", got)
		}
		p.old("anna")
		if got := approver(f.owner); got != resource.ApproverOther {
			t.Errorf("beside a real second owner: %q", got)
		}
		if got := approver(tokenOf(f.owner)); got != resource.ApproverOther {
			t.Errorf("their API token: %q", got)
		}
	})
}

func TestAskingForApprovalByChoice(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		p := newPeople(t, f)
		hosts := approvalHosts(t, f, 1)
		setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"reboot"}, TTL: 20 * time.Minute})
		anna := p.old("anna")
		if _, err := f.service.CreateRunTemplate(ctx, f.owner, "look", resource.RunTemplateSpec{Program: "uptime"}); err != nil {
			t.Fatal(err)
		}

		asked := run("uptime")
		asked.AskApproval = true
		op, err := f.service.SubmitOperation(ctx, f.owner, hosts, asked)
		if err != nil || op.Status.State != resource.OperationPendingApproval {
			t.Fatalf("asked by choice = %v %+v", err, op)
		}
		if left := time.Until(op.Status.Approval.ExpiresAt); left < 19*time.Minute || left > 20*time.Minute {
			t.Errorf("it waits %s, want the 20 minutes of the rule", left)
		}
		if queuedIDs(t, f)[op.ID] {
			t.Fatal("it is queued before anybody said yes")
		}
		if got := codes(op.Spec.ApprovalReasons); !reflect.DeepEqual(got, []string{resource.ApprovalAsked}) {
			t.Errorf("reasons = %v", got)
		}
		if _, err := f.service.ApproveOperation(ctx, f.owner, op.ID); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("who asked approved it: %v", err)
		}
		if _, err := f.service.ApproveOperation(ctx, anna, op.ID); err != nil {
			t.Fatal(err)
		}
		if !queuedIDs(t, f)[op.ID] {
			t.Fatal("an approved run is not queued")
		}

		// A rule that asks too is remembered beside the person.
		asked = run("reboot")
		asked.AskApproval = true
		both, err := f.service.SubmitOperation(ctx, f.operator, hosts, asked)
		if err != nil || !reflect.DeepEqual(codes(both.Spec.ApprovalReasons), []string{resource.ApprovalForProgram, resource.ApprovalAsked}) {
			t.Fatalf("a rule and a person: %v %+v", err, both)
		}
		fromTemplate, err := f.service.SubmitFromTemplate(ctx, f.owner, TemplateRunRequest{Template: TemplateRun{Ref: "look"}, HostIDs: hosts, AskApproval: true})
		if err != nil || fromTemplate.Status.State != resource.OperationPendingApproval {
			t.Fatalf("from a template: %v %+v", err, fromTemplate)
		}

		// The audit trail says who asked, and that it was by choice.
		byChoice := map[string]string{}
		for _, event := range auditActions(t, f, domain.AuditOperationCreated) {
			byChoice[event.TargetID] = event.Details["approval"] + "/" + event.Details["approval_asked"]
		}
		for id, want := range map[resource.ID]string{op.ID: "required/by_choice", both.ID: "required/by_choice", fromTemplate.ID: "required/by_choice"} {
			if byChoice[string(id)] != want {
				t.Errorf("audit of %s = %q, want %q", id, byChoice[string(id)], want)
			}
		}
	})
}

// With nobody else to say yes, a run asked for by choice would wait for nobody.
func TestAskingByChoiceNeedsAnotherPerson(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		p := newPeople(t, f)
		hosts := approvalHosts(t, f, 1)
		setDependency(t, f.service, "fresh", &freshFake{})
		p.alone()
		asked := run("uptime")
		asked.AskApproval = true
		before := len(auditActions(t, f, domain.AuditOperationCreated))
		for name, who := range map[string]domain.Principal{"the only owner": f.owner, "their API token": tokenOf(f.owner)} {
			_, err := f.service.SubmitOperation(ctx, who, hosts, asked)
			if !errors.Is(err, resource.ErrNobodyCanApprove) {
				t.Errorf("%s = %v, want ErrNobodyCanApprove", name, err)
			}
		}
		if got := len(auditActions(t, f, domain.AuditOperationCreated)); got != before {
			t.Errorf("%d refused runs were created", got-before)
		}
		// The owner is somebody else for an operator.
		if op, err := f.service.SubmitOperation(ctx, f.operator, hosts, asked); err != nil || op.Status.State != resource.OperationPendingApproval {
			t.Errorf("an operator = %v", err)
		}
		// When nobody can tell who is an owner, it is refused too.
		setDependency(t, f.service, "memberGrants", nil)
		if _, err := f.service.SubmitOperation(ctx, f.operator, hosts, asked); err == nil {
			t.Error("asked without knowing who can approve")
		}
	})
}

// Who may not run on these hosts learns nothing about rules or allowed programs.
func TestTheForecastIsForThoseWhoMayRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	if _, err := f.service.CreateRunTemplate(ctx, f.owner, "restart", resource.RunTemplateSpec{Program: "reboot"}); err != nil {
		t.Fatal(err)
	}
	setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"reboot"}, MinTargets: 1})
	policy, err := domain.NewExecutionPolicy(true, []string{"reboot"})
	if err != nil {
		t.Fatal(err)
	}
	f.execution.Store(&policy)

	elsewhere := f.reader
	elsewhere.EnvironmentRoles = map[int]domain.Role{99: domain.RoleOperator}
	readerToken := tokenOf(f.owner)
	readerToken.Role = domain.RoleReader
	for name, who := range map[string]domain.Principal{"a reader": f.reader, "an operator of another environment": elsewhere, "a reading token of an owner": readerToken} {
		for what, run := range map[string]RunPreview{"a listed program": previewOf("reboot"), "a refused program": previewOf("rm", "-rf", "/"),
			"a bad command": previewOf(""), "a template": {Template: &TemplateRun{Ref: "restart"}}, "no such template": {Template: &TemplateRun{Ref: "nothing"}}} {
			if got, err := tryForecast(f, who, hosts, run); err != nil || got != nil {
				t.Errorf("%s, %s: %+v, %v; want no word", name, what, got, err)
			}
		}
	}
	// A task for owners says nothing to an operator either.
	if got, err := tryForecast(f, f.operator, hosts, RunPreview{Task: resource.TaskSpec{Name: resource.TaskExecutorLook}}); err != nil || got != nil {
		t.Errorf("an owner's task for an operator: %+v, %v", got, err)
	}

	said := forecast(t, f, f.operator, hosts, previewOf("uptime"))
	if said == nil || said.Allowed || !strings.Contains(said.Refusal, "uptime") || said.NeedsApproval || said.Reasons != nil {
		t.Errorf("a program that is not allowed: %+v", said)
	}
	if _, err := tryForecast(f, f.operator, hosts, previewOf("")); err == nil {
		t.Error("a bad command is not refused")
	}
	if _, err := tryForecast(f, f.operator, hosts, RunPreview{Template: &TemplateRun{Ref: "nothing"}}); !errors.Is(err, resource.ErrRunTemplateNotFound) {
		t.Errorf("an unknown template = %v", err)
	}
}

// A reader of the run sees that somebody asked, and nothing about the rules.
func TestAReaderSeesNoRuleOnTheRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"reboot"}, MinTargets: 1})
	asked := run("reboot")
	asked.AskApproval = true
	op, err := f.service.SubmitOperation(ctx, f.operator, hosts, asked)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := f.service.GetOperation(ctx, f.reader, op.ID)
	if err != nil || !reflect.DeepEqual(shown.Spec.ApprovalReasons, []resource.ApprovalReason{{Code: resource.ApprovalAsked}}) {
		t.Fatalf("a reader sees %+v (%v)", shown.Spec.ApprovalReasons, err)
	}
	full, err := f.service.GetOperation(ctx, f.operator, op.ID)
	if err != nil || len(full.Spec.ApprovalReasons) != 3 {
		t.Fatalf("who may run sees %+v (%v)", full.Spec.ApprovalReasons, err)
	}
}

func TestAskingForApprovalIsPartOfTheRequest(t *testing.T) {
	t.Parallel()
	request := SubmitRequest{HostIDs: []resource.ID{"a"}, TaskRequest: run("uptime")}
	plain, err := request.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	// A key stored before the field existed still means the same request.
	if strings.Contains(string(plain), "pproval") {
		t.Errorf("the fingerprint of a request that does not ask changed: %s", plain)
	}
	request.AskApproval = true
	asked, err := request.fingerprint()
	if err != nil || sameFingerprint(plain, asked) {
		t.Errorf("asking is the same request as not asking: %s (%v)", asked, err)
	}
}

// A schedule has no such field, so a stored one cannot smuggle it in.
func TestAScheduleCannotAskForApproval(t *testing.T) {
	t.Parallel()
	encoded, err := json.Marshal(resource.ScheduleSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "askApproval") {
		t.Fatal("a schedule can ask for approval")
	}
	if _, found := reflect.TypeOf(resource.ScheduleSpec{}).FieldByName("AskApproval"); found {
		t.Fatal("a schedule can ask for approval")
	}
}
