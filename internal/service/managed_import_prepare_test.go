package service

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-133 §8: an import names only the hosts that lack a line, or of which
// nothing is known, with the assignments whose lines they lack.
func TestImportNamesHostsThatLackALine(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		request := importRequest(strings.Replace(importShop, "access: none", "access: deploy", 1))
		mustImport(t, f, f.owner, request)
		view, err := f.service.GetConfigAllowList(ctx, f.owner, "web-nginx")
		if err != nil || len(view.Lines) == 0 || len(view.Hosts) != 2 {
			t.Fatalf("%+v, %v", view, err)
		}
		hosts, lists := f.stores.ResourceHosts, f.stores.ResourceHosts.(resource.HostAllowListRepository)
		all := "# by hand\n" + strings.Join(view.Lines, "\n") + "\n"
		at := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
		id := map[string]resource.ID{}
		for _, host := range view.Hosts {
			id[host.Name] = host.HostID
		}
		see := func(name string, generation uint64, service bool, file string) {
			t.Helper()
			if err := lists.SaveHostAllowList(ctx, resource.NewHostAllowList(f.owner.WorkspaceID, id[name], generation, service, file, at)); err != nil {
				t.Fatal(err)
			}
		}
		generation := func(name string) uint64 {
			t.Helper()
			host, err := hosts.GetHost(ctx, f.owner.WorkspaceID, id[name])
			if err != nil {
				t.Fatal(err)
			}
			return host.Metadata.Generation
		}
		prepare := func() *ImportTodo {
			t.Helper()
			request.ValidateOnly = true
			for _, todo := range mustImport(t, f, f.owner, request).LeftToDo {
				if todo.Kind == "prepare" {
					return &todo
				}
			}
			return nil
		}
		want := func(todo *ImportTodo) {
			t.Helper()
			if got := prepare(); !reflect.DeepEqual(got, todo) {
				t.Fatalf("prepare = %+v, want %+v", got, todo)
			}
		}
		web := []string{"web-nginx"}
		// Nothing is known.
		want(&ImportTodo{Kind: "prepare", Names: []string{"web-01", "web-02"}, Assignments: web})

		see("web-01", generation("web-01"), true, all)
		see("web-02", generation("web-02"), true, "executor.probe\n")
		want(&ImportTodo{Kind: "prepare", Names: []string{"web-02"}, Assignments: web, Seen: []ImportHostSeen{{Host: "web-02", At: at}}})

		see("web-02", generation("web-02"), true, all)
		want(nil)
		// Lines without the service that reads them.
		see("web-02", generation("web-02"), false, all)
		want(&ImportTodo{Kind: "prepare", Names: []string{"web-02"}, Assignments: web, Seen: []ImportHostSeen{{Host: "web-02", At: at}}})
		// A list of the Host at another address says nothing about this one.
		see("web-02", generation("web-02")+1, true, all)
		want(&ImportTodo{Kind: "prepare", Names: []string{"web-02"}, Assignments: web})

		// The service was found missing after the list was seen.
		see("web-02", generation("web-02"), true, all)
		if _, err := hosts.(resource.HostRootExecutorRepository).SaveHostRootExecutor(ctx, resource.HostRootExecutor{WorkspaceID: f.owner.WorkspaceID,
			HostID: id["web-02"], HostGeneration: generation("web-02"), State: resource.RootExecutorMissing, CheckedAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		want(&ImportTodo{Kind: "prepare", Names: []string{"web-02"}, Assignments: web})
	})
}

// A host with the agent is not prepared from Machinarchy, so the import does not
// give a command for it.
func TestImportNamesAgentHostsApart(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		importProfile(t, f, "deploy")
		if _, err := f.service.CreateAccessProfile(ctx, f.owner, "by-agent", "",
			resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		request := importRequest(strings.Replace(importShop, "access: none", "access: by-agent", 1))
		mustImport(t, f, f.owner, request)
		view, err := f.service.GetConfigAllowList(ctx, f.owner, "web-nginx")
		if err != nil || len(view.Hosts) != 2 || view.Hosts[0].Agent == view.Hosts[1].Agent {
			t.Fatalf("the view says who has the agent: %+v, %v", view, err)
		}
		request.ValidateOnly = true
		for _, todo := range mustImport(t, f, f.owner, request).LeftToDo {
			if todo.Kind != "prepare" {
				continue
			}
			want := ImportTodo{Kind: "prepare", Names: []string{"web-01", "web-02"}, Assignments: []string{"web-nginx"},
				Agent: []string{"web-02"}, AgentAssignments: []string{"web-nginx"}}
			if !reflect.DeepEqual(todo, want) {
				t.Fatalf("prepare = %+v", todo)
			}
			return
		}
		t.Fatal("nothing to prepare")
	})
}
