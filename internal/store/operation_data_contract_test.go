package store_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/pkg/crypto"
)

// AUDIT S-07 (Phase 16): Operation specs, output and live progress carry a
// key ID and are bound to their row; unsealed values are refused and
// reported; a root-key rotation followed by rewrap leaves nothing on the old
// key, after which the old secret can be removed.
func testOperationDataKeys(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "data-keys")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "data-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "data-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	newOperation := func(name string, hosts int, detach bool) (*resource.Operation, []resource.ID) {
		var targets []resource.OperationTargetSpec
		var ids []resource.ID
		for i := range hosts {
			host, err := resource.NewHost(workspaceID, 0, fmt.Sprintf("%s-%d", name, i), nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, host.Metadata.ID)
			targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
				DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision})
		}
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: targets,
			Task: resource.ExecTask([]string{"echo", name}, detach, 600), Concurrency: hosts}, now)
		if err != nil {
			t.Fatal(err)
		}
		if name == "first" {
			op.IdempotencyKey, op.RequestFingerprint = "data-keys-1", []byte("secret-request")
		}
		if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		expected := op.Revision
		if err := op.Start(now); err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.UpdateOperation(ctx, op, expected); err != nil {
			t.Fatal(err)
		}
		return op, ids
	}

	// One finished target with output, one running detached target with progress.
	first, hosts := newOperation("first", 2, true)
	exit := 0
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: first.ID,
		HostID:      hosts[0],
		State:       resource.TargetRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: workspaceID,
		OperationID: first.ID,
		HostID:      hosts[0],
		State:       resource.TargetSucceeded,
		Result:      &resource.TargetResult{ExitCode: &exit, Stdout: "secret-output"},
	}); err != nil {
		t.Fatal(err)
	}
	detached := f.stores.Operations.(resource.DetachedTargetRepository)
	if err := detached.RecordTargetLaunch(ctx, workspaceID, first.ID, hosts[1], resource.LaunchHandle{Mode: "setsid", PID: 1,
		Endpoint: "10.0.0.1:22", LaunchedAt: now, Deadline: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	var live resource.LiveOutput
	live.Stdout.Apply(0, 13, []byte("secret-stream"))
	if err := detached.UpdateTargetLive(ctx, workspaceID, first.ID, hosts[1], live); err != nil {
		t.Fatal(err)
	}

	raw := f.raw(t)
	column := func(query string, args ...any) []string {
		rows, err := raw.Query(f.pick(query, strings.ReplaceAll(strings.ReplaceAll(query, "= ?", "= $1"), "?", "$1")), args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var values []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			values = append(values, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return values
	}
	stored := func() []string {
		sealed := append(column(`SELECT spec_encrypted FROM operations WHERE workspace_id = ?`, workspaceID),
			column(`SELECT request_sealed FROM operations WHERE workspace_id = ? AND request_sealed <> ''`, workspaceID)...)
		return append(sealed,
			column(`SELECT t.output FROM operation_targets t JOIN operations o ON o.id = t.operation_id WHERE o.workspace_id = ? AND t.output <> ''`, workspaceID)...)
	}
	storedLive := func() []string {
		return column(`SELECT t.live FROM operation_targets t JOIN operations o ON o.id = t.operation_id WHERE o.workspace_id = ? AND t.live <> ''`, workspaceID)
	}
	schedule := newSchedule(t, workspaceID, "sealed", "secret-scheduled-argument")
	if err := f.stores.Operations.(resource.ScheduleRepository).CreateSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	storedSchedule := func() []string {
		return column(`SELECT definition_sealed FROM schedules WHERE workspace_id = ?`, workspaceID)
	}
	parsed, err := resource.ParseWorkflowDocument([]byte(`{"apiVersion":"machinarchy.io/workflow/v1","stages":[{"steps":[{"id":"one","kind":"run","argv":["echo","secret-step"],"timeoutSeconds":60}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	workflow, version, err := resource.NewWorkflow(workspaceID, "sealed-workflow", parsed, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.(resource.WorkflowRepository).CreateWorkflow(ctx, workflow, version); err != nil {
		t.Fatal(err)
	}
	storedWorkflow := func() []string {
		return column(`SELECT definition_sealed FROM workflow_versions WHERE workspace_id = ?`, workspaceID)
	}
	secretArgument := "secret-template-argument"
	template, revision, err := resource.NewRunTemplate(workspaceID, "sealed-template", resource.RunTemplateSpec{Program: "echo",
		Args: []resource.RunTemplateArg{{Value: &secretArgument}}}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.(resource.RunTemplateRepository).CreateRunTemplate(ctx, template, revision); err != nil {
		t.Fatal(err)
	}
	storedTemplate := func() []string {
		return column(`SELECT definition_sealed FROM run_template_revisions WHERE workspace_id = ?`, workspaceID)
	}
	imports := f.stores.Operations.(resource.ImportRepository)
	imported, err := imports.LockImport(ctx, workspaceID, "sealed-import")
	if err != nil {
		t.Fatal(err)
	}
	if err := imports.SaveImport(ctx, imported, resource.ImportSave{Number: resource.ImportNumber{Number: 1, CreatedAt: now}, Content: resource.ImportContent(`"secret-file"`)}); err != nil {
		t.Fatal(err)
	}
	storedImport := func() []string {
		return column(`SELECT content_sealed FROM import_numbers WHERE workspace_id = ?`, workspaceID)
	}
	all := append(append(append(append(append(stored(), storedLive()...), storedSchedule()...), storedWorkflow()...), storedTemplate()...), storedImport()...)
	if len(all) != 8 {
		t.Fatalf("expected spec, request, output, progress, schedule, workflow, template and import, got %d values", len(all))
	}
	for _, value := range all {
		if !strings.HasPrefix(value, `{"v":2,"k":"local:bootstrap-v1",`) || strings.Contains(value, "secret-") {
			t.Fatalf("stored value lacks a key ID or leaks plaintext: %.80s", value)
		}
	}

	// Bound to its row: a spec copied to another Operation does not open.
	second, _ := newOperation("second", 1, false)
	specs := column(`SELECT spec_encrypted FROM operations WHERE id = ?`, string(first.ID))
	original := column(`SELECT spec_encrypted FROM operations WHERE id = ?`, string(second.ID))
	exec := func(sqliteSQL, postgresSQL string, args ...any) {
		if _, err := raw.Exec(f.pick(sqliteSQL, postgresSQL), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE operations SET spec_encrypted = ? WHERE id = ?`, `UPDATE operations SET spec_encrypted = $1 WHERE id = $2`, specs[0], string(second.ID))
	if _, err := f.stores.Operations.GetOperation(ctx, workspaceID, second.ID); err == nil {
		t.Fatal("a spec moved to another Operation opened")
	}
	exec(`UPDATE operations SET spec_encrypted = ? WHERE id = ?`, `UPDATE operations SET spec_encrypted = $1 WHERE id = $2`, original[0], string(second.ID))

	// A value with no key ID or AAD is refused even though the configured
	// secret's key would decrypt it, and it is counted.
	unsealedOp, unsealedHosts := newOperation("unsealed", 1, false)
	oldKey, err := crypto.DeriveKey(testEncryptionSecret, "machinarchy-operation-spec-v1")
	if err != nil {
		t.Fatal(err)
	}
	specJSON, _ := json.Marshal(unsealedOp.Spec)
	sealedSpec := column(`SELECT spec_encrypted FROM operations WHERE id = ?`, string(unsealedOp.ID))[0]
	setSpec := func(value string) {
		exec(`UPDATE operations SET spec_encrypted = ? WHERE id = ?`, `UPDATE operations SET spec_encrypted = $1 WHERE id = $2`, value, string(unsealedOp.ID))
	}
	setOutput := func(value string) {
		exec(`UPDATE operation_targets SET output = ? WHERE operation_id = ? AND host_id = ?`,
			`UPDATE operation_targets SET output = $1 WHERE operation_id = $2 AND host_id = $3`,
			value, string(unsealedOp.ID), string(unsealedHosts[0]))
	}
	counter := f.stores.Operations.(interface {
		CountUnsealedOperationData(context.Context) (int64, error)
	})
	wantUnsealed := func(want int64) {
		t.Helper()
		if got, err := counter.CountUnsealedOperationData(ctx); err != nil || got != want {
			t.Fatalf("unsealed values = %d, %v, want %d", got, err, want)
		}
	}
	wantUnsealed(0)
	setSpec(unsealedValue(t, specJSON, oldKey))
	setOutput(unsealedValue(t, []byte("unsealed-output"), oldKey))
	wantUnsealed(2)
	if _, err := f.stores.Operations.GetOperation(ctx, workspaceID, unsealedOp.ID); !errors.Is(err, resources.ErrUnsealedData) {
		t.Fatalf("unsealed Operation read = %v", err)
	}
	if _, _, err := f.stores.Operations.(interface {
		RewrapOperationData(context.Context, string, int) (int, int64, error)
	}).RewrapOperationData(ctx, "bootstrap-v1", 10); !errors.Is(err, resources.ErrUnsealedData) {
		t.Fatalf("rewrap with unsealed values = %v", err)
	}
	setSpec(sealedSpec)
	setOutput("")
	wantUnsealed(0)
	read := func(stores *store.Stores, id resource.ID) *resource.Operation {
		t.Helper()
		op, err := stores.Operations.GetOperation(ctx, workspaceID, id)
		if err != nil {
			t.Fatalf("read Operation %s: %v", id, err)
		}
		return op
	}
	if got := read(f.stores, unsealedOp.ID); got.Spec.Task.Argv()[1] != "unsealed" {
		t.Fatalf("restored Operation = %+v", got.Spec)
	}

	// Rotate the root key: the old secret moves to the keyring.
	const newSecret = "rotated-test-secret-with-more-than-thirty-two-bytes"
	reopen := func(keys *secrets.LocalProvider) *store.Stores {
		cfg := f.cfg
		cfg.EncryptionSecret, cfg.Keys = newSecret, keys
		stores, err := store.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stores.Close() })
		return stores
	}
	rotatedKeys, err := secrets.NewLocalProvider("v2", newSecret, map[string]string{"bootstrap-v1": testEncryptionSecret})
	if err != nil {
		t.Fatal(err)
	}
	rotated := reopen(rotatedKeys)
	if got := read(rotated, first.ID); got.Status.Targets[0].Result.Stdout != "secret-output" {
		t.Fatal("old data unreadable during the rotation")
	}
	rewrapper := rotated.Operations.(interface {
		RewrapOperationData(context.Context, string, int) (int, int64, error)
	})
	total, rounds := 0, 0
	for {
		rewrapped, remaining, err := rewrapper.RewrapOperationData(ctx, "bootstrap-v1", 1)
		if err != nil {
			t.Fatal(err)
		}
		total += rewrapped
		rounds++
		if remaining == 0 {
			break
		}
		if rounds > 20 {
			t.Fatalf("rewrap does not converge: %d remaining", remaining)
		}
	}
	// 3 Operations' specs, one request, one output, one progress
	// value, one schedule, one workflow version, one run template revision
	// and one import.
	if total != 10 {
		t.Fatalf("rewrapped %d values, want 10", total)
	}
	for _, value := range append(append(append(append(append(stored(), storedLive()...), storedSchedule()...), storedWorkflow()...), storedTemplate()...), storedImport()...) {
		if !strings.HasPrefix(value, `{"v":2,"k":"local:v2",`) {
			t.Fatalf("value not on the new key after rewrap: %.60s", value)
		}
	}

	// The old secret is gone: everything still reads.
	onlyNew, err := secrets.NewLocalProvider("v2", newSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	final := reopen(onlyNew)
	if _, request, err := final.Operations.(resource.IdempotencyRepository).FindOperationByKey(ctx, workspaceID, 7, "data-keys-1"); err != nil || string(request) != "secret-request" {
		t.Fatalf("request unreadable after the old key was removed: %q, %v", request, err)
	}
	if got, err := final.Operations.(resource.ScheduleRepository).GetSchedule(ctx, workspaceID, "sealed"); err != nil || got.Spec.Task.Argv()[1] != "secret-scheduled-argument" {
		t.Fatalf("schedule unreadable after the old key was removed: %v", err)
	}
	if got, err := final.Operations.(resource.RunTemplateRepository).GetRunTemplateRevision(ctx, workspaceID, template.ID, 1); err != nil || *got.Spec.Args[0].Value != secretArgument {
		t.Fatalf("template after rewrap = %v", err)
	}
	if _, content, err := final.Operations.(resource.ImportRepository).GetImportNumber(ctx, workspaceID, imported.ID, 1); err != nil || string(content) != `"secret-file"` {
		t.Fatalf("import after rewrap = %q, %v", content, err)
	}
	if got, err := final.Operations.(resource.WorkflowRepository).GetWorkflowVersion(ctx, workspaceID, workflow.ID, 1); err != nil || got.SHA256 != parsed.SHA256 {
		t.Fatalf("workflow unreadable after the old key was removed: %v", err)
	}
	if got := read(final, first.ID); got.Status.Targets[0].Result.Stdout != "secret-output" {
		t.Fatal("output unreadable after the old key was removed")
	}
	if _, err := final.Operations.(resource.DetachedTargetRepository).GetTargetLive(ctx, workspaceID, first.ID, hosts[1]); err != nil {
		t.Fatalf("live progress unreadable after the old key was removed: %v", err)
	}
}

// unsealedValue is base64 AES-GCM with no key ID or AAD.
func unsealedValue(t *testing.T, plain, key []byte) string {
	t.Helper()
	sealed, err := crypto.EncryptBytes(plain, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(sealed)
}
