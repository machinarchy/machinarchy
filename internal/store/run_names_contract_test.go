package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testRunNames covers what the run list reads to name a run: its command, its
// template, who started it and, when asked, where its Hosts are.
func testRunNames(t *testing.T, f *fixture) {
	ctx := context.Background()
	olena := f.member(t, "olena", domain.RoleOperator)
	workspaceID, now := olena.WorkspaceID, time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspaceID, "names-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "names-secret", Version: 1}, Enabled: true}, olena.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	environment := &domain.Environment{WorkspaceID: workspaceID, Name: "names-staging"}
	if err := f.stores.Environments.CreateEnvironment(ctx, environment); err != nil {
		t.Fatal(err)
	}
	var targets []resource.OperationTargetSpec
	for name, environmentID := range map[string]int{"names-1": environment.ID, "names-2": environment.ID, "names-nowhere": 0} {
		host, err := resource.NewHost(workspaceID, environmentID, name, nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
	}
	template := &resource.RunTemplateRef{ID: profile.ID, Name: "restart-web", Revision: 3}
	add := func(actor int, task resource.TaskSpec, from *resource.RunTemplateRef, age time.Duration) resource.ID {
		t.Helper()
		spec := resource.OperationSpec{Targets: targets, Task: task, Template: from}
		if task.IsCommand() {
			spec.Concurrency = 1
		}
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: actor}, spec, now.Add(-age))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		return op.ID
	}
	add(olena.ID, resource.ExecTask([]string{"systemctl", "restart", "nginx"}, false, 30), template, 0)
	add(olena.ID+1000, resource.ExecTask([]string{"uptime"}, false, 30), nil, time.Second) // the person is gone
	add(olena.ID, resource.TaskSpec{Name: "system.facts", TimeoutSeconds: 30}, nil, 2*time.Second)
	broken := add(olena.ID, resource.ExecTask([]string{"df"}, false, 30), nil, 3*time.Second)
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(`UPDATE operations SET spec_encrypted = 'broken' WHERE id = ?`,
		`UPDATE operations SET spec_encrypted = 'broken' WHERE id = $1`), string(broken)); err != nil {
		t.Fatal(err)
	}

	for _, places := range []bool{false, true} {
		runs, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID, HostEnvironments: places})
		if err != nil || len(runs) != 4 {
			t.Fatalf("list = %+v, %v; want every run, also one whose spec cannot be read", runs, err)
		}
		for i, want := range []struct{ command, person string }{
			{"systemctl restart nginx", "olena"}, {"uptime", ""}, {"", "olena"}, {"", "olena"},
		} {
			got := runs[i]
			if got.Command != want.command || got.CreatedByUsername != want.person || (got.Template != nil) != (i == 0) {
				t.Errorf("run %d = %+v, want %+v", i, got, want)
			}
			if got.Title != "" || got.TitleHidden || got.CreatedByName != "" {
				t.Errorf("run %d = %+v: who may read it is for the service to say", i, got)
			}
			if got.Targets[resource.TargetPending] != len(targets) {
				t.Errorf("run %d targets = %v, want %d pending", i, got.Targets, len(targets))
			}
			seen := map[int]bool{}
			for _, id := range got.HostEnvironments {
				seen[id] = true
			}
			if len(got.HostEnvironments) != len(seen) || (places && (len(seen) != 2 || !seen[0] || !seen[environment.ID])) || (!places && len(seen) != 0) {
				t.Errorf("run %d environments = %v, asked %v", i, got.HostEnvironments, places)
			}
		}
		if from := runs[0].Template; from == nil || *from != *template {
			t.Errorf("template = %+v, want %+v", from, template)
		}
	}
}
