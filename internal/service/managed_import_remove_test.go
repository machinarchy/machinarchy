package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func removalLines(list *ImportRemoval) []string {
	var out []string
	for _, line := range list.Lines {
		text := line.Action + " " + line.Kind + " " + line.Name
		if line.Why != "" {
			text += ": " + line.Why
		}
		out = append(out, text)
	}
	return out
}

func lookAtRemoval(t *testing.T, f *managedFixture, who domain.Principal, name string) *ImportRemoval {
	t.Helper()
	list, err := f.service.Remove(context.Background(), who, name, ImportRemovalRequest{ValidateOnly: true})
	if err != nil || !list.ValidateOnly || list.Hash == "" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	return list
}

func namesOf(t *testing.T, f *managedFixture) (names []string) {
	t.Helper()
	ctx := context.Background()
	environments, err := f.stores.Environments.ListEnvironments(ctx, f.owner.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range environments {
		names = append(names, one.Name)
	}
	hosts, err := f.service.ListHosts(ctx, f.owner, HostQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range hosts.Items {
		names = append(names, one.Metadata.Name)
	}
	templates, err := f.service.ListRunTemplates(ctx, f.owner, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range templates.Items {
		names = append(names, one.Name)
	}
	configs, err := f.service.ListConfigurations(ctx, f.owner, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range configs.Items {
		names = append(names, one.Name)
	}
	assignments, err := f.service.ListConfigAssignments(ctx, f.owner, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range assignments.Items {
		names = append(names, one.Name)
	}
	slices.Sort(names)
	return names
}

func hostNamedIn(t *testing.T, f *managedFixture, name string) *resource.Host {
	t.Helper()
	page, err := f.service.ListHosts(context.Background(), f.owner, HostQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range page.Items {
		if page.Items[i].Metadata.Name == name {
			return &page.Items[i]
		}
	}
	t.Fatalf("no host %s", name)
	return nil
}

func TestImportRemoveTakesAllBack(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		before := namesOf(t, f)
		mustImport(t, f, f.owner, importRequest(importShop))
		full := namesOf(t, f)

		list := lookAtRemoval(t, f, f.operator, "shop")
		want := []string{"goes env staging", "goes host web-01", "goes host web-02", "goes template disk-space", "goes config nginx", "goes assignment web-nginx"}
		if got := removalLines(list); !slices.Equal(got, want) {
			t.Fatalf("list = %v", got)
		}
		if got := namesOf(t, f); !slices.Equal(got, full) {
			t.Fatalf("the list removed something: %v", got)
		}
		if _, err := f.service.Remove(ctx, f.operator, "shop", ImportRemovalRequest{}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("without a list = %v", err)
		}
		if _, err := f.service.Remove(ctx, f.operator, "none", ImportRemovalRequest{ValidateOnly: true}); !errors.Is(err, resource.ErrImportNotFound) {
			t.Errorf("an unknown import = %v", err)
		}

		// Something changes after the list: nothing goes, and the new list comes.
		host := hostNamedIn(t, f, "web-02")
		if _, err := f.service.SetHostLabels(ctx, f.owner, host.Metadata.ID, host.Metadata.Revision, map[string]string{"tier": "db"}); err != nil {
			t.Fatal(err)
		}
		var changed *ImportRemovalChangedError
		if _, err := f.service.Remove(ctx, f.operator, "shop", ImportRemovalRequest{ExpectHash: list.Hash}); !errors.As(err, &changed) || !errors.Is(err, resource.ErrConflict) || changed.List.Hash == list.Hash {
			t.Fatalf("an old list = %v", err)
		}
		if got := namesOf(t, f); !slices.Equal(got, full) {
			t.Fatalf("a refused removal removed something: %v", got)
		}

		removed, err := f.service.Remove(ctx, f.operator, "shop", ImportRemovalRequest{ExpectHash: changed.List.Hash})
		if err != nil || removed.ValidateOnly || !slices.Equal(removalLines(removed), want) {
			t.Fatalf("removed = %+v, %v", removed, err)
		}
		if got := namesOf(t, f); !slices.Equal(got, before) {
			t.Errorf("left = %v, want %v", got, before)
		}
		if _, err := f.service.GetImport(ctx, f.owner, "shop"); !errors.Is(err, resource.ErrImportNotFound) {
			t.Errorf("the import = %v", err)
		}
		events, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditImportRemoved})
		if err != nil || len(events) != 1 || events[0].Details["removed"] != "6" || events[0].Details["stayed"] != "0" || events[0].Details["name"] != "shop" {
			t.Errorf("events = %+v, %v", events, err)
		}
		deleted, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditResourceHostDeleted})
		if err != nil || len(deleted) != 2 || deleted[0].Details["import"] != "shop" {
			t.Errorf("host events = %+v, %v", deleted, err)
		}
		// The name is free again, and starts at number 1.
		if again := mustImport(t, f, f.owner, importRequest(importShop)); again.Number != 1 {
			t.Errorf("again = %+v", again)
		}
	})
}

func TestImportRemoveKeepsWhatIsUsed(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		mustImport(t, f, f.owner, oneFile("name: base\nenvs: [{name: staging}]\nhosts:\n"+hostLine("old", "")))
		// staging and old belong to another import, extra was made by hand.
		mustImport(t, f, f.owner, oneFile("name: first\nenvs: [{name: named}, {name: free}, {name: member}, {name: full}]\nhosts:\n"+hostLine("extra", "")))
		_, err := f.service.CreateHostGroup(ctx, f.operator, "watch", resource.HostGroupSpec{Selector: "environment in (named, other)"})
		must(err)
		lookAtFirst := lookAtRemoval(t, f, f.owner, "first")
		if got := removalLines(lookAtFirst); !slices.Contains(got, "stays env named: the group watch names it") || !slices.Contains(got, "goes env free") || !slices.Contains(got, "goes host extra") {
			t.Errorf("first = %v", got)
		}
		environments, err := f.stores.Environments.ListEnvironments(ctx, f.owner.WorkspaceID)
		must(err)
		for _, environment := range environments {
			switch environment.Name {
			case "member":
				tokens, err := NewAPITokenService(f.stores.Access)
				must(err)
				_, err = tokens.Create(ctx, f.owner, domain.NewAPIToken{Name: "ci", Role: domain.RoleReader, Environments: []domain.TokenEnvironment{{Environment: "member"}}})
				must(err)
			case "full":
				host, err := resource.NewHost(f.owner.WorkspaceID, environment.ID, "byhand", nil, resource.HostSpec{AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.99:22"}}, environment.CreatedAt)
				must(err)
				must(f.stores.ResourceHosts.CreateHost(ctx, host))
			}
		}
		if got := removalLines(lookAtRemoval(t, f, f.owner, "first")); !slices.Contains(got, "stays env member: an API token is limited to it") || !slices.Contains(got, "stays env full: there are hosts in it") {
			t.Errorf("first = %v", got)
		}

		text := "name: shop\nhosts:\n" + hostLine("sched", "") + hostLine("listed", "") + hostLine("needed", "") + hostLine("deep", "") + hostLine("alone", ", tags: {tier: web}") + hostLine("old", "") +
			"configs: [{name: used, file: nginx.yaml}, {name: flow, file: nginx.yaml}, {name: loose, file: nginx.yaml}]\n" +
			"assignments:\n  - {name: by-flow, config: flow, env: staging, targets: tier=web, maxTargets: 5}\n  - {name: gone, config: loose, env: staging, targets: tier=web, maxTargets: 5}\n"
		mistakes := refusedImport(t, f, f.owner, importRequest(text))
		wantMistake(t, mistakes, 8, `belongs to the import "base"`)
		if got := removalLines(lookAtRemoval(t, f, f.owner, "base")); !slices.Equal(got, []string{"stays env staging: there are hosts in it", "goes host old"}) {
			t.Errorf("base = %v", got)
		}
		// base lets go of old, so shop takes it: it was there before shop.
		mustImport(t, f, f.owner, oneFile("name: base\nenvs: [{name: staging}]\n"))
		mustImport(t, f, f.owner, importRequest(text))

		host := func(name string) resource.ID { return hostNamedIn(t, f, name).Metadata.ID }
		schedule := scheduleSpec([]string{"uptime"}, host("sched"))
		stored, err := resource.NewSchedule(f.owner.WorkspaceID, "nightly", schedule, resource.ActorRef{UserID: f.owner.UserID}, hostNamedIn(t, f, "sched").Metadata.CreatedAt)
		must(err)
		must(f.stores.ResourceHosts.(resource.ScheduleRepository).CreateSchedule(ctx, stored))
		configuration, err := f.service.GetConfiguration(ctx, f.owner, "used")
		must(err)
		mine := detect(configuration.ID, 1, 5)
		mine.Targets = domain.TargetRule{Include: []string{"LISTED"}}
		_, err = f.service.CreateConfigAssignment(ctx, f.operator, "mine", mine, "")
		must(err)
		_, err = f.service.CreateHostRelationship(ctx, f.operator, HostRelationshipEndSpec{Host: "listed"}, HostRelationshipEndSpec{Host: "needed"})
		must(err)
		_, err = f.service.CreateHostRelationship(ctx, f.operator, HostRelationshipEndSpec{Host: "needed"}, HostRelationshipEndSpec{Host: "deep"})
		must(err)
		_, err = f.service.CreateHostRelationship(ctx, f.operator, HostRelationshipEndSpec{Host: "alone"}, HostRelationshipEndSpec{Host: "old"})
		must(err)
		_, err = f.service.CreateWorkflow(ctx, f.operator, "maintain", []byte(`{"apiVersion":"machinarchy.io/workflow/v1","stages":[{"steps":[{"id":"apply","kind":"apply","assignment":"by-flow"}]}]}`))
		must(err)

		want := []string{"goes host alone", "stays host deep: the host needed depends on it", "stays host listed: the assignment mine names it", "stays host needed: the host listed depends on it",
			"stays host old: it was there before the import", "stays host sched: the schedule nightly names it", "stays config flow: the assignment by-flow uses it", "goes config loose",
			"stays config used: the assignment mine uses it", "stays assignment by-flow: the workflow maintain uses it", "goes assignment gone"}
		list := lookAtRemoval(t, f, f.operator, "shop")
		if got := removalLines(list); !slices.Equal(got, want) {
			t.Fatalf("list = %s", strings.Join(got, "\n"))
		}
		kept := slices.DeleteFunc(namesOf(t, f), func(name string) bool { return slices.Contains([]string{"alone", "loose", "gone"}, name) })
		if _, err := f.service.Remove(ctx, f.operator, "shop", ImportRemovalRequest{ExpectHash: list.Hash}); err != nil {
			t.Fatal(err)
		}
		if got := namesOf(t, f); !slices.Equal(got, kept) {
			t.Errorf("left = %v, want %v", got, kept)
		}
		// What stayed belongs to nothing, so another import can take it.
		if got := actions(mustImport(t, f, f.owner, oneFile("name: other\nhosts:\n"+hostLine("deep", "")))); !slices.Equal(got, []string{"taken host deep"}) {
			t.Errorf("taken = %v", got)
		}
	})
}

func TestImportRemoveIsAllOrNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	mustImport(t, f.managedFixture, f.owner, oneFile("name: both\nhosts:\n  - {name: a, address: 192.0.2.61, env: staging, access: none}\n  - {name: b, address: 192.0.2.62, env: production, access: none}\n"))
	mustImport(t, f.managedFixture, f.owner, oneFile("name: wide\ntemplates: [{name: disk, program: df}]\n"))
	full := namesOf(t, f.managedFixture)

	// Whoever may not delete each thing deletes none.
	limited := f.operator
	limited.APITokenID, limited.TokenEnvironments = 9, map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	importer := f.operator
	importer.APITokenID, importer.TokenOnly = 10, domain.TokenOnlyImport
	for who, principal := range map[string]domain.Principal{"a member of staging": f.member, "a reader": f.reader, "a token of staging": limited, "a token that can only import": importer} {
		for _, name := range []string{"both", "wide"} {
			if _, err := f.service.Remove(ctx, principal, name, ImportRemovalRequest{ValidateOnly: true}); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("%s, %s = %v", who, name, err)
			}
		}
	}

	// A protected environment is named, and only when something goes from it.
	yes := true
	if _, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: f.production.ID, WorkspaceID: f.owner.WorkspaceID, Name: "production", Protected: &yes}); err != nil {
		t.Fatal(err)
	}
	list := lookAtRemoval(t, f.managedFixture, f.operator, "both")
	if !slices.Equal(list.ConfirmEnvironment, []string{"production"}) {
		t.Errorf("confirm = %v", list.ConfirmEnvironment)
	}
	for _, confirmed := range [][]string{nil, {"staging"}} {
		if _, err := f.service.Remove(ctx, f.operator, "both", ImportRemovalRequest{ExpectHash: list.Hash, ConfirmEnvironment: confirmed}); !errors.Is(err, domain.ErrProtectedEnvironmentConfirmation) {
			t.Errorf("confirmed %v = %v", confirmed, err)
		}
	}
	if got := namesOf(t, f.managedFixture); !slices.Equal(got, full) {
		t.Errorf("a refused removal removed something: %v", got)
	}

	// A run that has not ended holds everything.
	if _, err := f.stores.DB.ExecContext(ctx, "UPDATE environments SET protected=FALSE"); err != nil {
		t.Fatal(err)
	}
	f.startRun(t, inStaging)
	id := f.hostsIn(inStaging)[0]
	if _, err := f.stores.DB.ExecContext(ctx, "INSERT INTO import_things(workspace_id,kind,thing_id,import_id,existed,tags) SELECT workspace_id,'host',?,id,FALSE,'[]' FROM imports WHERE name='both'", string(id)); err != nil {
		t.Fatal(err)
	}
	host, err := f.service.GetHost(ctx, f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	var running *ImportRunningError
	if _, err := f.service.Remove(ctx, f.operator, "both", ImportRemovalRequest{ValidateOnly: true}); !errors.As(err, &running) || !slices.Equal(running.Hosts, []string{host.Metadata.Name}) {
		t.Errorf("with a run = %v", err)
	}
	if got := namesOf(t, f.managedFixture); !slices.Equal(got, full) {
		t.Errorf("a refused removal removed something: %v", got)
	}
}
