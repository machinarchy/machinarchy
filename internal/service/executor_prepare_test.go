package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

func sudoProfile(t *testing.T, f *managedFixture) resource.ID {
	t.Helper()
	secret, err := f.secrets.Create(context.Background(), f.owner, secrets.Input{Name: "admin-key", Purpose: secrets.PurposeSSHCredential, Value: "admin material"})
	if err != nil {
		t.Fatal(err)
	}
	sudo, err := f.service.CreateAccessProfile(context.Background(), f.owner, "sudo", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Authentication: resource.AuthenticationPrivateKey, Username: "admin", Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return sudo.ID
}

// lookAt submits a look and ends it with lists; a Host without one failed.
func lookAt(t *testing.T, f *managedFixture, hosts []resource.ID, lists map[resource.ID]string) resource.ID {
	t.Helper()
	op, err := f.service.SubmitOperation(context.Background(), f.owner, hosts, TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorLook}})
	if err != nil {
		t.Fatal(err)
	}
	if op.Status.State != resource.OperationQueued {
		t.Fatalf("a look waits: %s", op.Status.State)
	}
	finishObserve(t, f, op.ID, func(host resource.ID) (resource.TargetState, resource.TargetResult) {
		list, ok := lists[host]
		if !ok {
			return resource.TargetFailed, resource.TargetResult{ErrorClass: resource.ErrorClassAllowListUnreadable}
		}
		output, err := json.Marshal(resource.NewExecutorLook(true, list != "", list))
		if err != nil {
			t.Fatal(err)
		}
		return resource.TargetSucceeded, resource.TargetResult{Output: string(output)}
	})
	return op.ID
}

func added(list resource.PrepareList) []string {
	lines := make([]string, len(list.Add))
	for i, line := range list.Add {
		lines[i] = line.Line
	}
	return lines
}

// ADR-133: an owner makes executor.prepare from a look. It always waits for
// another owner, and its targets carry the sudo profile.
func TestPrepareHosts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 3)
		sudo := sudoProfile(t, f)
		assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0]), string(hosts[1])}}, "motd")
		look := lookAt(t, f, hosts, map[resource.ID]string{hosts[0]: "config.observe file /etc/motd\n", hosts[1]: "", hosts[2]: "executor.probe\n"})
		request := HostPrepareRequest{LookID: look, HostIDs: hosts[:2], AccessProfileID: sudo, Assignments: []string{"motd"}, Allow: []string{"config.apply group sudo"}}

		shown, err := f.service.PrepareHosts(ctx, f.owner, request, true)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Operation != nil || len(shown.Lists) != 2 || len(shown.Assignments) != 1 || shown.Assignments[0].Name != "motd" {
			t.Fatalf("%+v", shown)
		}
		own, err := f.service.GetHost(ctx, f.owner, hosts[0])
		if err != nil {
			t.Fatal(err)
		}
		profile, err := f.stores.ResourceProfiles.GetAccessProfile(ctx, f.owner.WorkspaceID, own.Spec.AccessProfileID)
		if err != nil {
			t.Fatal(err)
		}
		revision, err := f.stores.ResourceProfiles.GetAccessProfileRevision(ctx, f.owner.WorkspaceID, profile.ID, profile.CurrentRevision)
		if err != nil {
			t.Fatal(err)
		}
		if want := (resource.PrepareLogin{User: revision.Spec.Username, Profile: profile.ID, Revision: revision.Revision}); want.User == "" || shown.Lists[0].Login != want {
			t.Fatalf("login %+v, want %+v", shown.Lists[0].Login, want)
		}
		sudoRevision, err := f.stores.ResourceProfiles.GetAccessProfileRevision(ctx, f.owner.WorkspaceID, sudo, 1)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := f.stores.ResourceProfiles.GetAccessProfile(ctx, f.owner.WorkspaceID, sudo)
		if err != nil {
			t.Fatal(err)
		}
		access := resource.PrepareAccess{Name: entry.Name, User: sudoRevision.Spec.Username, Revision: 1}
		if shown.Access == nil || *shown.Access != access || access.User == "" {
			t.Fatalf("sudo access entry %+v, want %+v", shown.Access, access)
		}
		if got := added(shown.Lists[0]); !slices.Equal(got, []string{"config.apply file /etc/motd", "config.apply group sudo"}) || !shown.Lists[0].Add[1].Root {
			t.Fatalf("first host: %+v", shown.Lists[0])
		}
		if got := added(shown.Lists[1]); len(got) != 3 || shown.Lists[1].BeforeSum != resource.NoAllowFile {
			t.Fatalf("second host: %+v", shown.Lists[1])
		}
		if held := auditActions(t, f, domain.AuditOperationApproved); len(held) != 0 {
			t.Fatal("validateOnly did something")
		}

		made, err := f.service.PrepareHosts(ctx, f.owner, request, false)
		if err != nil {
			t.Fatal(err)
		}
		op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, made.Operation.ID)
		if err != nil {
			t.Fatal(err)
		}
		if op.Status.State != resource.OperationPendingApproval || op.Status.Approval == nil || queuedIDs(t, f)[op.ID] {
			t.Fatalf("not held: %s", op.Status.State)
		}
		for _, target := range op.Spec.Targets {
			if target.AccessProfileID != sudo {
				t.Fatalf("target profile %s", target.AccessProfileID)
			}
		}
		if input, err := op.Spec.Task.PrepareInput(); err != nil || len(input.Lists) != 2 || input.Look != look || input.Access == nil || *input.Access != access {
			t.Fatalf("stored: %+v, %v", input, err)
		}
		if _, err := f.service.ApproveOperation(ctx, f.owner, op.ID); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("self-approval: %v", err)
		}
		if _, err := f.service.ApproveOperation(ctx, f.operator, op.ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("an operator approved: %v", err)
		}
		second := f.operator
		second.Role = domain.RoleOwner
		approved, err := f.service.ApproveOperation(ctx, second, op.ID)
		if err != nil || !approved.ApprovedBySecondPerson() {
			t.Fatalf("approval: %v %+v", err, approved)
		}

		// The store refuses one that would run unapproved.
		forged, err := resource.NewOperation(f.owner.WorkspaceID, resource.ActorRef{UserID: f.owner.UserID},
			resource.OperationSpec{Targets: op.Spec.Targets, Task: op.Spec.Task}, op.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.CreateOperation(ctx, forged); !errors.Is(err, resource.ErrInvalidResource) {
			t.Fatalf("stored without approval: %v", err)
		}
	})
}

func TestPrepareHostsTakesLinesBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	sudo := sudoProfile(t, f)
	assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0])}}, "motd")
	const byHand = "# mine\nsystem.facts\n"
	before, err := resource.NewPrepareList(resource.NewExecutorLook(true, true, byHand), []resource.AllowLine{
		{Line: "config.apply file /etc/motd", From: resource.AllowFromAssignment}, {Line: "config.apply file /etc/old", From: resource.AllowFromAssignment},
		{Line: "executor.probe", From: resource.AllowFromPerson}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before.Hosts = hosts[:1]
	_, list, _, _ := resource.PrepareInput{Lists: []resource.PrepareList{before}}.ForHost(hosts[0])
	look := lookAt(t, f, hosts, map[resource.ID]string{hosts[0]: list, hosts[1]: byHand})

	unused, err := f.service.PrepareHosts(ctx, f.owner, HostPrepareRequest{LookID: look, AccessProfileID: sudo, DropUnused: true}, true)
	if err != nil || len(unused.Lists) != 2 || !slices.Equal(unused.Lists[0].Drop, []string{"config.apply file /etc/old"}) || unused.Lists[1].Changes() {
		t.Fatalf("%+v, %v", unused, err)
	}
	one, err := f.service.PrepareHosts(ctx, f.owner, HostPrepareRequest{LookID: look, AccessProfileID: sudo, Drop: []string{"executor.probe"}}, true)
	if err != nil || !slices.Equal(one.Lists[0].Drop, []string{"executor.probe"}) || one.Lists[1].Changes() {
		t.Fatalf("%+v, %v", one, err)
	}
	removed, err := f.service.PrepareHosts(ctx, f.owner, HostPrepareRequest{LookID: look, AccessProfileID: sudo, Remove: true}, true)
	if err != nil || len(removed.Lists[0].Drop) != 3 || removed.Lists[0].AfterSum != removed.Lists[1].BeforeSum {
		t.Fatalf("%+v, %v", removed, err)
	}
	if _, err := f.service.PrepareHosts(ctx, f.owner, HostPrepareRequest{LookID: look, AccessProfileID: sudo, Drop: []string{"system.facts"}}, true); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("a line by hand: %v", err)
	}
}

func TestPrepareHostsRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 3)
	sudo := sudoProfile(t, f)
	assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0])}}, "motd")
	look := lookAt(t, f, hosts, map[resource.ID]string{hosts[0]: "", hosts[1]: ""})
	own, err := f.service.GetHost(ctx, f.owner, hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	unknown, _ := resource.NewResourceID()
	other, err := f.service.SubmitOperation(ctx, f.owner, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := f.service.SubmitOperation(ctx, f.owner, hosts, TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorLook}})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		change func(*HostPrepareRequest)
		says   string
	}{
		"no look":                {func(r *HostPrepareRequest) { r.LookID = "" }, "lookId"},
		"unknown look":           {func(r *HostPrepareRequest) { r.LookID = unknown }, ""},
		"not a look":             {func(r *HostPrepareRequest) { r.LookID = other.ID }, "lookId"},
		"a look that runs":       {func(r *HostPrepareRequest) { r.LookID = waiting.ID }, "finished"},
		"no profile":             {func(r *HostPrepareRequest) { r.AccessProfileID = "" }, "sudo"},
		"unknown profile":        {func(r *HostPrepareRequest) { r.AccessProfileID = unknown }, ""},
		"the host's own profile": {func(r *HostPrepareRequest) { r.AccessProfileID = own.Spec.AccessProfileID }, "separate"},
		"a host not looked at":   {func(r *HostPrepareRequest) { r.HostIDs = []resource.ID{unknown} }, "not part"},
		"a look that failed":     {func(r *HostPrepareRequest) { r.HostIDs = hosts }, "web-c"},
		"no host of assignment":  {func(r *HostPrepareRequest) { r.HostIDs, r.Assignments = hosts[1:2], []string{"motd"} }, "matches none"},
		"one host too many":      {func(r *HostPrepareRequest) { r.HostIDs, r.Assignments = hosts[:2], []string{"motd"} }, "web-b"},
		"unknown assignment":     {func(r *HostPrepareRequest) { r.Assignments = []string{"x"} }, ""},
		"remove with lines":      {func(r *HostPrepareRequest) { r.Remove, r.Allow = true, []string{"executor.probe"} }, "remove takes no"},
		"drop nothing":           {func(r *HostPrepareRequest) { r.Drop = []string{"executor.probe"} }, "no list"},
		"a folder":               {func(r *HostPrepareRequest) { r.Allow = []string{"config.apply file /etc/"} }, "folder"},
		"exec.run":               {func(r *HostPrepareRequest) { r.Allow = []string{"exec.run"} }, "signing key"},
		"executor.upgrade":       {func(r *HostPrepareRequest) { r.Allow = []string{"executor.upgrade"} }, "signing key"},
		"config.apply":           {func(r *HostPrepareRequest) { r.Allow = []string{"config.apply"} }, "for each item"},
	} {
		request := HostPrepareRequest{LookID: look, HostIDs: hosts[:1], AccessProfileID: sudo}
		tc.change(&request)
		if _, err := f.service.PrepareHosts(ctx, f.owner, request, false); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}

	token := f.owner
	token.APITokenID = 7
	for name, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader, "nobody": {}, "token": token} {
		if _, err := f.service.PrepareHosts(ctx, principal, HostPrepareRequest{LookID: look, HostIDs: hosts[:1], AccessProfileID: sudo}, true); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "token" {
			continue // the API gives a token no role
		}
		if _, err := f.service.SubmitOperation(ctx, principal, hosts, TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorLook}}); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s looks: %v", name, err)
		}
	}
	for _, task := range []resource.TaskSpec{{Name: resource.TaskExecutorLook},
		{Name: resource.TaskExecutorPrepare, Input: json.RawMessage(`{"profile":"` + string(sudo) + `","allow":[]}`)}} {
		if _, err := f.service.CreateSchedule(ctx, f.owner, "nightly", resource.ScheduleSpec{HostIDs: hosts, Task: task,
			Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"}}, ""); err == nil {
			t.Errorf("%s was scheduled", task.Name)
		}
	}

	// Nobody submits executor.prepare itself, and an older command is told why.
	if _, err := f.service.SubmitOperation(ctx, f.owner, hosts, TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorPrepare,
		Input: json.RawMessage(`{"profile":"` + string(sudo) + `","allow":["executor.probe"]}`)}}); !errors.Is(err, resource.ErrPrepareOutdated) {
		t.Errorf("an older command: %v", err)
	}
	made, err := f.service.PrepareHosts(ctx, f.owner, HostPrepareRequest{LookID: look, HostIDs: hosts[:1], AccessProfileID: sudo}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.SubmitOperation(ctx, f.owner, hosts[:1], TaskRequest{Task: made.Operation.Spec.Task}); err == nil || !strings.Contains(err.Error(), "cannot be submitted") {
		t.Errorf("submitted by hand: %v", err)
	}
}
