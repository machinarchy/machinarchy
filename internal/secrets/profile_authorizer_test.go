package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type bindingFixture struct {
	profile   *resource.AccessProfile
	revisions map[uint64]*resource.AccessProfileRevision
	host      *resource.Host
	operation *resource.Operation
}

func (f *bindingFixture) GetAccessProfile(_ context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	if workspace != f.profile.WorkspaceID || id != f.profile.ID {
		return nil, resource.ErrAccessProfileNotFound
	}
	return f.profile, nil
}
func (f *bindingFixture) GetAccessProfileRevision(_ context.Context, workspace domain.WorkspaceID, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
	if workspace != f.profile.WorkspaceID || id != f.profile.ID || f.revisions[revision] == nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	return f.revisions[revision], nil
}
func (f *bindingFixture) GetHost(_ context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	if workspace != f.host.Metadata.WorkspaceID || id != f.host.Metadata.ID {
		return nil, resource.ErrHostNotFound
	}
	return f.host, nil
}
func (f *bindingFixture) GetOperation(_ context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	if f.operation == nil || workspace != f.operation.WorkspaceID || id != f.operation.ID {
		return nil, resource.ErrOperationNotFound
	}
	return f.operation, nil
}

func TestProfileAuthorizerBindsSecretToTrustedWorkloadAndResources(t *testing.T) {
	fixture := newBindingFixture(t)
	cm, err := NewProfileAuthorizer(fixture, WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	request := ResolutionRequest{WorkloadID: WorkloadControlManager, Ref: Ref{ID: "ssh-secret", Version: 3}, Purpose: PurposeSSHCredential,
		WorkspaceID: fixture.profile.WorkspaceID, AccessProfileID: string(fixture.profile.ID), AccessProfileRevision: 1, HostID: string(fixture.host.Metadata.ID)}
	if err := cm.AuthorizeSecretResolution(context.Background(), request); err != nil {
		t.Fatalf("valid Host binding denied: %v", err)
	}
	request.Ref.Version++
	if err := cm.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong secret version was not denied: %v", err)
	}
	request.Ref.Version--
	request.WorkspaceID++
	if err := cm.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("foreign workspace was not denied: %v", err)
	}
}

func TestProfileAuthorizerBindsOperationsToCapturedRevision(t *testing.T) {
	fixture := newBindingFixture(t)
	operation, err := resource.NewOperation(fixture.profile.WorkspaceID, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: fixture.host.Metadata.ID, HostGeneration: fixture.host.Metadata.Generation,
			DisplayName: fixture.host.Metadata.Name, AccessProfileID: fixture.profile.ID, AccessProfileRevision: 1}},
		Task: resource.ExecTask([]string{"true"}, false, 30), Concurrency: 1,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fixture.operation = operation
	worker, err := NewProfileAuthorizer(fixture, WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	request := ResolutionRequest{WorkloadID: WorkloadDispatcher, Ref: Ref{ID: "ssh-secret", Version: 3}, Purpose: PurposeSSHCredential,
		WorkspaceID: fixture.profile.WorkspaceID, AccessProfileID: string(fixture.profile.ID), AccessProfileRevision: 1,
		HostID: string(fixture.host.Metadata.ID), OperationID: string(operation.ID)}
	if err := worker.AuthorizeSecretResolution(context.Background(), request); err != nil {
		t.Fatalf("valid Operation snapshot denied: %v", err)
	}
	request.OperationID = string(fixture.host.Metadata.ID)
	if err := worker.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong Operation binding was not denied: %v", err)
	}
	fixture.profile.CurrentRevision = 2
	fixture.revisions[2] = &resource.AccessProfileRevision{ProfileID: fixture.profile.ID, WorkspaceID: fixture.profile.WorkspaceID, Revision: 2,
		Spec: resource.AccessProfileSpec{Enabled: false}, CreatedAt: time.Now(), CreatedBy: 1}
	request.OperationID = string(operation.ID)
	if err := worker.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled profile did not revoke Operation credential access: %v", err)
	}
}

func newBindingFixture(t *testing.T) *bindingFixture {
	t.Helper()
	profile, revision, err := resource.NewAccessProfile(7, "profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy",
		Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "ssh-secret", Version: 3}, Enabled: true}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(7, 0, "host", nil, resource.HostSpec{AccessProfileID: profile.ID}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return &bindingFixture{profile: profile, revisions: map[uint64]*resource.AccessProfileRevision{1: &revision}, host: host}
}

// targetFixture adds the single-row target read; GetOperation must then not
// be used (it loads and decrypts the whole Operation).
type targetFixture struct {
	*bindingFixture
	fullReads int
}

func (f *targetFixture) GetOperation(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	f.fullReads++
	return f.bindingFixture.GetOperation(ctx, workspace, id)
}

func (f *targetFixture) GetOperationTarget(_ context.Context, workspace domain.WorkspaceID, operationID, hostID resource.ID) (resource.OperationState, resource.OperationTargetSpec, error) {
	op := f.operation
	if op == nil || workspace != op.WorkspaceID || operationID != op.ID {
		return "", resource.OperationTargetSpec{}, resource.ErrOperationNotFound
	}
	for _, target := range op.Spec.Targets {
		if target.HostID == hostID {
			return op.Status.State, target, nil
		}
	}
	return "", resource.OperationTargetSpec{}, resource.ErrOperationNotFound
}

func TestProfileAuthorizerSingleRowTargetRead(t *testing.T) {
	fixture := &targetFixture{bindingFixture: newBindingFixture(t)}
	operation, err := resource.NewOperation(fixture.profile.WorkspaceID, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: fixture.host.Metadata.ID, HostGeneration: fixture.host.Metadata.Generation,
			DisplayName: fixture.host.Metadata.Name, AccessProfileID: fixture.profile.ID, AccessProfileRevision: 1}},
		Task: resource.ExecTask([]string{"true"}, false, 30), Concurrency: 1,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fixture.operation = operation
	worker, err := NewProfileAuthorizer(fixture, WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	request := ResolutionRequest{WorkloadID: WorkloadDispatcher, Ref: Ref{ID: "ssh-secret", Version: 3}, Purpose: PurposeSSHCredential,
		WorkspaceID: fixture.profile.WorkspaceID, AccessProfileID: string(fixture.profile.ID), AccessProfileRevision: 1,
		HostID: string(fixture.host.Metadata.ID), OperationID: string(operation.ID)}
	if err := worker.AuthorizeSecretResolution(context.Background(), request); err != nil {
		t.Fatalf("valid target denied: %v", err)
	}
	fixture.host.Metadata.Generation++ // the Host changed since the Operation captured it
	if err := worker.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a changed Host was not denied: %v", err)
	}
	fixture.host.Metadata.Generation--
	request.AccessProfileRevision = 2
	if err := worker.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a revision the Operation did not capture was not denied: %v", err)
	}
	request.AccessProfileRevision = 1
	operation.Status.State = resource.OperationSucceeded
	if err := worker.AuthorizeSecretResolution(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a finished Operation was not denied: %v", err)
	}
	if fixture.fullReads != 0 {
		t.Fatalf("the full Operation was read %d times", fixture.fullReads)
	}
}

// A profile that is not the Host's own is released only to the Operation
// worker, for an approved executor.prepare that names it (ADR-075 §4.4).
func TestProfileAuthorizerElevation(t *testing.T) {
	fixture := newBindingFixture(t)
	own, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	fixture.host.Spec.AccessProfileID = own // the fixture's profile is the sudo one
	list, err := resource.NewPrepareList(resource.NewExecutorLook(false, false, ""), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	list.Hosts, list.Login = []resource.ID{fixture.host.Metadata.ID}, resource.PrepareLogin{User: "deploy", Profile: own, Revision: 1}
	input, err := json.Marshal(resource.PrepareInput{Profile: fixture.profile.ID, Look: own, Lists: []resource.PrepareList{list}})
	if err != nil {
		t.Fatal(err)
	}
	prepare := resource.TaskSpec{Name: resource.TaskExecutorPrepare, Input: input, TimeoutSeconds: 30}
	spec := resource.OperationSpec{Targets: []resource.OperationTargetSpec{{HostID: fixture.host.Metadata.ID,
		HostGeneration: fixture.host.Metadata.Generation, DisplayName: fixture.host.Metadata.Name,
		AccessProfileID: fixture.profile.ID, AccessProfileRevision: 1}}, Task: prepare}
	operation, err := resource.NewOperation(fixture.profile.WorkspaceID, resource.ActorRef{UserID: 1}, spec, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.RequireApproval(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	fixture.operation = operation
	request := ResolutionRequest{WorkloadID: WorkloadDispatcher, Ref: Ref{ID: "ssh-secret", Version: 3}, Purpose: PurposeSSHCredential,
		WorkspaceID: fixture.profile.WorkspaceID, AccessProfileID: string(fixture.profile.ID), AccessProfileRevision: 1,
		HostID: string(fixture.host.Metadata.ID), OperationID: string(operation.ID)}
	authorize := func(workload WorkloadID, request ResolutionRequest) error {
		authorizer, err := NewProfileAuthorizer(fixture, workload)
		if err != nil {
			t.Fatal(err)
		}
		request.WorkloadID = workload
		return authorizer.AuthorizeSecretResolution(context.Background(), request)
	}
	denied := func(name string, workload WorkloadID, request ResolutionRequest) {
		t.Helper()
		if err := authorize(workload, request); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: %v", name, err)
		}
	}
	denied("waiting for approval", WorkloadDispatcher, request)
	operation.Status.State = resource.OperationQueued
	operation.Status.Approval.Decision, operation.Status.Approval.DecidedByUserID = resource.ApprovalApproved, 1
	denied("approved by the initiator", WorkloadDispatcher, request)
	// The only owner confirmed it (ADR-133 §5). Without the note that says why,
	// or for more hosts than one owner may prepare, it is no decision.
	operation.Status.Approval.Decision = resource.ApprovalConfirmed
	denied("confirmed without a note", WorkloadDispatcher, request)
	operation.Status.Approval.Note = "confirmed by the only owner, who also asked for it"
	if err := authorize(WorkloadDispatcher, request); err != nil {
		t.Fatalf("confirmed prepare denied: %v", err)
	}
	targets := operation.Spec.Targets
	operation.Spec.Targets = slices.Repeat(targets, resource.MaxPrepareHostsAlone+1)
	denied("confirmed for too many hosts", WorkloadDispatcher, request)
	operation.Spec.Targets = targets
	operation.Status.Approval.Note = ""
	operation.Status.Approval.Decision = resource.ApprovalApproved
	operation.Status.Approval.DecidedByUserID = 2
	if err := authorize(WorkloadDispatcher, request); err != nil {
		t.Fatalf("approved prepare denied: %v", err)
	}
	denied("control manager", WorkloadControlManager, request)
	other := request
	other.OperationID = string(own)
	denied("unknown operation", WorkloadDispatcher, other)
	operation.Spec.Task = resource.ExecTask([]string{"true"}, false, 30)
	denied("another task", WorkloadDispatcher, request)
	operation.Spec.Task = prepare
	operation.Spec.Task.Input = json.RawMessage(`{"profile":"` + string(own) + `","allow":[]}`)
	denied("another profile named", WorkloadDispatcher, request)
	operation.Spec.Task = prepare
	operation.Status.State = resource.OperationSucceeded
	denied("finished", WorkloadDispatcher, request)
}
