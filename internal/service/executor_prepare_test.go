package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// ADR-075 §4.4: only an owner submits executor.prepare, it always waits for
// another owner, its targets carry the sudo profile and it cannot be scheduled.
func TestExecutorPrepareSubmission(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 1)
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "admin-key", Purpose: secrets.PurposeSSHCredential, Value: "admin material"})
	if err != nil {
		t.Fatal(err)
	}
	sudo, err := f.service.CreateAccessProfile(ctx, f.owner, "sudo", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Authentication: resource.AuthenticationPrivateKey, Username: "admin", Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	request := func(profile resource.ID) TaskRequest {
		input, err := json.Marshal(resource.PrepareInput{Profile: profile, Allow: []string{"executor.probe"}})
		if err != nil {
			t.Fatal(err)
		}
		return TaskRequest{Task: resource.TaskSpec{Name: resource.TaskExecutorPrepare, Input: input}}
	}

	for name, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader} {
		if _, err := f.service.SubmitOperation(ctx, principal, hosts, request(sudo.ID)); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	host, err := f.service.GetHost(ctx, f.owner, hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.SubmitOperation(ctx, f.owner, hosts, request(host.Spec.AccessProfileID)); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("the host's own profile: %v", err)
	}
	unknown, _ := resource.NewResourceID()
	if _, err := f.service.SubmitOperation(ctx, f.owner, hosts, request(unknown)); !errors.Is(err, resource.ErrAccessProfileNotFound) {
		t.Errorf("unknown profile: %v", err)
	}
	if _, err := f.service.CreateSchedule(ctx, f.owner, "nightly", resource.ScheduleSpec{HostIDs: hosts, Task: request(sudo.ID).Task,
		Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"}}, ""); err == nil || !strings.Contains(err.Error(), "cannot be scheduled") {
		t.Errorf("schedule: %v", err)
	}

	bare := request(sudo.ID)
	bare.Task.Input = json.RawMessage(strings.Replace(string(bare.Task.Input), "executor.probe", "config.apply", 1))
	if _, err := f.service.SubmitOperation(ctx, f.owner, hosts, bare); !errors.Is(err, resource.ErrInvalidResource) || !strings.Contains(err.Error(), "for each item") {
		t.Errorf("a configuration task by name: %v", err)
	}

	// The default policy requires no approval for anything else.
	op, err := f.service.SubmitOperation(ctx, f.owner, hosts, request(sudo.ID))
	if err != nil {
		t.Fatal(err)
	}
	if op.Status.State != resource.OperationPendingApproval || op.Status.Approval == nil || queuedIDs(t, f)[op.ID] {
		t.Fatalf("not held: %s", op.Status.State)
	}
	if op.Spec.Targets[0].AccessProfileID != sudo.ID {
		t.Fatalf("target profile %s", op.Spec.Targets[0].AccessProfileID)
	}
	if _, err := f.service.ApproveOperation(ctx, f.owner, op.ID); !errors.Is(err, resource.ErrSelfApproval) {
		t.Fatalf("self-approval: %v", err)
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
}
