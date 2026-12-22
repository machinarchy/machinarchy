package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

func TestExportOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	f.execution.Store(&domain.ExecutionPolicy{Enabled: true, AllowAny: true})
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "deploy-key", Purpose: secrets.PurposeSSHCredential, Value: "key material"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := s.CreateAccessProfile(ctx, f.owner, "web", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Authentication: resource.AuthenticationPrivateKey, Username: "deploy", Enabled: true,
		Credential: resource.SecretReference{ID: secret.ID, Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.CreateHost(ctx, f.owner, "web-1", nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID,
		AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.10:22", Trust: []string{"SHA256:test"}}})
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.SubmitOperation(ctx, f.operator, []resource.ID{host.Metadata.ID}, TaskRequest{Task: resource.ExecTask([]string{"env"}, false, 30), Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.ExportOperation(ctx, f.operator, op.ID); !errors.Is(err, resource.ErrOperationNotFinished) {
		t.Fatalf("export of a queued run = %v, want ErrOperationNotFinished", err)
	}
	// Finish it with output on its target.
	stored, err := f.stores.Operations.GetOperation(ctx, f.operator.WorkspaceID, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = stored.Start(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, stored, stored.Revision-1); err != nil {
		t.Fatal(err)
	}
	exit := 0
	if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: f.operator.WorkspaceID,
		OperationID: op.ID,
		HostID:      host.Metadata.ID,
		State:       resource.TargetSucceeded,
		Result:      &resource.TargetResult{ExitCode: &exit, Stdout: "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	if stored, err = f.stores.Operations.GetOperation(ctx, f.operator.WorkspaceID, op.ID); err != nil {
		t.Fatal(err)
	}
	if err = stored.Finish(resource.OperationSucceeded, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, stored, stored.Revision-1); err != nil {
		t.Fatal(err)
	}

	// Output can carry secrets: readers and other workspaces get nothing.
	if _, err := s.ExportOperation(ctx, f.reader, op.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader export = %v, want permission denied", err)
	}
	if _, err := s.ExportOperation(ctx, domain.Principal{UserID: 1, WorkspaceID: 0, Role: domain.RoleOwner}, op.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("export without a workspace = %v", err)
	}
	other := f.operator
	other.WorkspaceID += 1000
	if _, err := s.ExportOperation(ctx, other, op.ID); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("cross-workspace export = %v, want not found", err)
	}
	if events, _ := f.stores.Audit.ListAuditEvents(ctx, f.operator.WorkspaceID, domain.AuditFilter{Action: domain.AuditOperationExported}); len(events) != 0 {
		t.Fatalf("refused exports were audited: %d events", len(events))
	}

	exported, err := s.ExportOperation(ctx, f.operator, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if exported.Operation.ID != op.ID || exported.ExportedAt.IsZero() || len(exported.Operation.Status.Targets) != 1 ||
		exported.Operation.Status.Targets[0].Result == nil || exported.Operation.Status.Targets[0].Result.Stdout != "hello" {
		t.Fatalf("export = %+v", exported)
	}
	events, err := f.stores.Audit.ListAuditEvents(ctx, f.operator.WorkspaceID, domain.AuditFilter{Action: domain.AuditOperationExported})
	if err != nil || len(events) != 1 || events[0].TargetID != string(op.ID) || events[0].Details["targets"] != "1" {
		t.Fatalf("export audit events = %+v, %v", events, err)
	}
	for _, v := range events[0].Details {
		if v == "hello" {
			t.Fatal("audit event carries output")
		}
	}
}
