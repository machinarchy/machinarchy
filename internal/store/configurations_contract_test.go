package store_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func parsedFile(t *testing.T, path string) *resource.ParsedConfiguration {
	t.Helper()
	parsed, err := resource.ParseConfigurationDocument([]byte(
		"apiVersion: machinarchy.io/config/v1\nitems:\n  - {id: a, type: file, spec: {path: " + path + ", content: x}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func createConfiguration(t *testing.T, repository resource.ConfigurationRepository, workspaceID domain.WorkspaceID, name string) *resource.Configuration {
	t.Helper()
	configuration, first, err := resource.NewConfiguration(workspaceID, name, parsedFile(t, "/etc/a"), 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfiguration(context.Background(), configuration, first); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return configuration
}

func testConfigurations(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	other := f.newWorkspace(t, "other")
	events := countRows(t, f, `SELECT COUNT(*) FROM audit_events`)
	web := createConfiguration(t, repository, 1, "web")
	createConfiguration(t, repository, other, "web")

	duplicate, first, err := resource.NewConfiguration(1, "web", parsedFile(t, "/etc/b"), 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfiguration(ctx, duplicate, first); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("duplicate name = %v", err)
	}
	for _, ref := range []string{"web", string(web.ID)} {
		got, err := repository.GetConfiguration(ctx, 1, ref)
		if err != nil || got.ID != web.ID || got.LatestRevision != 1 {
			t.Fatalf("get %s = %+v, %v", ref, got, err)
		}
	}
	if _, err := repository.GetConfiguration(ctx, other, string(web.ID)); !errors.Is(err, resource.ErrConfigurationNotFound) {
		t.Fatalf("cross-workspace get = %v", err)
	}
	if _, err := repository.GetConfigurationRevision(ctx, other, web.ID, 1); !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
		t.Fatalf("cross-workspace revision = %v", err)
	}
	stored, err := repository.GetConfigurationRevision(ctx, 1, web.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if found, err := repository.FindConfigurationRevision(ctx, 1, web.ID, stored.SHA256); err != nil || found.Number != 1 || found.VerifyDigest() != nil {
		t.Fatalf("find by digest = %+v, %v", found, err)
	}
	if _, err := repository.FindConfigurationRevision(ctx, other, web.ID, stored.SHA256); !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
		t.Fatalf("cross-workspace find = %v", err)
	}
	foreign := resource.NewConfigurationRevision(other, web.ID, 2, parsedFile(t, "/etc/b"), 1, time.Now())
	if err := repository.PublishConfigurationRevision(ctx, foreign); !errors.Is(err, resource.ErrConfigurationNotFound) {
		t.Fatalf("cross-workspace publish = %v", err)
	}

	// Concurrent publishes of one number: one wins.
	second := parsedFile(t, "/etc/second")
	results := make([]error, 4)
	var wait sync.WaitGroup
	for i := range results {
		wait.Add(1)
		go func() {
			defer wait.Done()
			results[i] = repository.PublishConfigurationRevision(ctx, resource.NewConfigurationRevision(1, web.ID, 2, second, 1, time.Now()))
		}()
	}
	wait.Wait()
	published := 0
	for _, err := range results {
		switch {
		case err == nil:
			published++
		case !errors.Is(err, resource.ErrConflict):
			t.Fatalf("publish = %v", err)
		}
	}
	if published != 1 {
		t.Fatalf("published %d times", published)
	}
	gap := resource.NewConfigurationRevision(1, web.ID, 4, second, 1, time.Now())
	if err := repository.PublishConfigurationRevision(ctx, gap); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("skipped number = %v", err)
	}

	got, err := repository.GetConfigurationRevision(ctx, 1, web.ID, 2)
	if err != nil || string(got.Document) != string(second.Canonical) || got.SHA256 != second.SHA256 {
		t.Fatalf("revision = %+v, %v", got, err)
	}
	if page, err := repository.ListConfigurationRevisions(ctx, 1, web.ID, 1, 10); err != nil || len(page) != 1 || page[0].Number != 2 {
		t.Fatalf("revisions after 1 = %+v, %v", page, err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, `UPDATE configuration_revisions SET document='{}'`); err == nil {
		t.Fatal("a revision was edited")
	}
	if list, err := repository.ListConfigurations(ctx, 1, "", 10); err != nil || len(list) != 1 || list[0].LatestRevision != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}

	if err := repository.DeleteConfiguration(ctx, other, web.ID, 2); !errors.Is(err, resource.ErrConfigurationNotFound) {
		t.Fatalf("cross-workspace delete = %v", err)
	}
	if err := repository.DeleteConfiguration(ctx, 1, web.ID, 1); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := repository.DeleteConfiguration(ctx, 1, web.ID, 2); err != nil {
		t.Fatal(err)
	}
	if left := countRows(t, f, `SELECT COUNT(*) FROM configuration_revisions WHERE workspace_id=1`); left != 0 {
		t.Fatalf("%d revisions left", left)
	}
	// Workspace 1: create, publish and delete. The other workspace: create.
	if after := countRows(t, f, `SELECT COUNT(*) FROM audit_events`); after != events+4 {
		t.Fatalf("audit events = %d, want %d", after, events+4)
	}
}

func testConfigAssignments(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	other := f.newWorkspace(t, "other")
	web := createConfiguration(t, repository, 1, "web")
	foreign := createConfiguration(t, repository, other, "foreign")
	spec := resource.ConfigAssignmentSpec{ConfigurationID: web.ID, Revision: 1,
		Targets: domain.TargetRule{Selector: "role=web"}, MaxTargets: 5, MaxBatchSize: 4, ConfirmEnvironment: []string{"prod"}}
	build := func(workspaceID domain.WorkspaceID, name string, spec resource.ConfigAssignmentSpec) *resource.ConfigAssignment {
		t.Helper()
		assignment, err := resource.NewConfigAssignment(workspaceID, name, spec, 1, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return assignment
	}

	missing, outside := spec, spec
	missing.Revision, outside.ConfigurationID = 2, foreign.ID
	if err := repository.CreateConfigAssignment(ctx, build(1, "missing", missing)); !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
		t.Fatalf("missing revision = %v", err)
	}
	if err := repository.CreateConfigAssignment(ctx, build(1, "outside", outside)); !errors.Is(err, resource.ErrConfigurationNotFound) {
		t.Fatalf("another workspace's configuration = %v", err)
	}
	unknown := build(1, "unknown", spec)
	unknown.Mode = "apply"
	if err := repository.CreateConfigAssignment(ctx, unknown); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("unknown mode = %v", err)
	}

	events := countRows(t, f, `SELECT COUNT(*) FROM audit_events`)
	assignment := build(1, "web", spec)
	assignment.AcceptedHosts = []resource.AcceptedHost{{HostID: web.ID, Binding: "b"}}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, build(1, "web", spec)); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("duplicate name = %v", err)
	}
	for _, ref := range []string{"web", string(assignment.ID)} {
		got, err := repository.GetConfigAssignment(ctx, 1, ref)
		if err != nil || !reflect.DeepEqual(got.ConfigAssignmentSpec, assignment.ConfigAssignmentSpec) ||
			!reflect.DeepEqual(got.AcceptedHosts, assignment.AcceptedHosts) || got.UpdatedBy != 1 {
			t.Fatalf("get %s = %+v, %v", ref, got, err)
		}
	}
	if _, err := repository.GetConfigAssignment(ctx, other, string(assignment.ID)); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("cross-workspace get = %v", err)
	}
	if list, err := repository.ListConfigAssignments(ctx, other, "", 10); err != nil || len(list) != 0 {
		t.Fatalf("cross-workspace list = %+v, %v", list, err)
	}

	change := *assignment
	change.Name, change.CreatedBy, change.UpdatedBy, change.MaxTargets, change.AcceptedHosts = "renamed", 9, 2, 7, nil
	change.MaxBatchSize = 2
	if err := repository.UpdateConfigAssignment(ctx, &change, 9); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	if err := repository.UpdateConfigAssignment(ctx, &change, 1); err != nil {
		t.Fatal(err)
	}
	got, err := repository.GetConfigAssignment(ctx, 1, "web")
	if err != nil || got.ResourceVersion != 2 || got.MaxTargets != 7 || got.MaxBatchSize != 2 || got.UpdatedBy != 2 || got.CreatedBy != 1 ||
		len(got.AcceptedHosts) != 0 || change.Name != "web" {
		t.Fatalf("after update = %+v, %v", got, err)
	}

	if err := repository.DeleteConfiguration(ctx, 1, web.ID, 1); !errors.Is(err, resource.ErrConfigurationInUse) {
		t.Fatalf("delete a used configuration = %v", err)
	}
	if err := repository.DeleteConfigAssignment(ctx, other, assignment.ID, 2); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("cross-workspace delete = %v", err)
	}
	if err := repository.DeleteConfigAssignment(ctx, 1, assignment.ID, 1); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := repository.DeleteConfigAssignment(ctx, 1, assignment.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := repository.DeleteConfiguration(ctx, 1, web.ID, 1); err != nil {
		t.Fatal(err)
	}
	// Create, update, delete and the Configuration delete; refusals add none.
	if after := countRows(t, f, `SELECT COUNT(*) FROM audit_events`); after != events+4 {
		t.Fatalf("audit events = %d, want %d", after, events+4)
	}
}
