package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func newGroup(t *testing.T, workspaceID domain.WorkspaceID, name string) *resource.HostGroup {
	t.Helper()
	group, err := resource.NewHostGroup(workspaceID, name, resource.HostGroupSpec{Selector: "role=" + name}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return group
}

func countRows(t *testing.T, f *fixture, query string) int {
	t.Helper()
	var count int
	if err := f.stores.DB.QueryRowContext(context.Background(), query).Scan(&count); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return count
}

func testHostGroups(t *testing.T, f *fixture) {
	ctx := context.Background()
	groups := f.stores.ResourceHosts.(resource.HostGroupRepository)
	other := f.newWorkspace(t, "other")
	create := func(workspaceID domain.WorkspaceID, name string, includes ...string) *resource.HostGroup {
		t.Helper()
		group := newGroup(t, workspaceID, name)
		if err := groups.CreateHostGroup(ctx, group, includes); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return group
	}
	web := create(1, "web")
	all := create(1, "all", "web", string(web.ID))
	foreign := create(other, "web")

	for _, ref := range []string{"all", string(all.ID)} {
		got, err := groups.GetHostGroup(ctx, 1, ref)
		if err != nil || got.ID != all.ID || got.Selector != "role=all" || !reflect.DeepEqual(got.Includes, []resource.ID{web.ID}) {
			t.Fatalf("get %s = %+v, %v", ref, got, err)
		}
	}
	// Other workspaces see and include nothing.
	for _, ref := range []string{"all", string(all.ID)} {
		if _, err := groups.GetHostGroup(ctx, other, ref); !errors.Is(err, resource.ErrHostGroupNotFound) {
			t.Fatalf("cross-workspace get error = %v", err)
		}
	}
	if err := groups.CreateHostGroup(ctx, newGroup(t, 1, "outside"), []string{string(foreign.ID)}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("include outside the workspace error = %v", err)
	}
	if _, err := groups.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
		WorkspaceID:      other,
		ID:               web.ID,
		ExpectedRevision: 1,
		Spec:             resource.HostGroupSpec{Selector: "a"},
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrHostGroupNotFound) {
		t.Fatalf("cross-workspace update error = %v", err)
	}
	if err := groups.DeleteHostGroup(ctx, other, web.ID, 1); !errors.Is(err, resource.ErrHostGroupNotFound) {
		t.Fatalf("cross-workspace delete error = %v", err)
	}
	if err := groups.CreateHostGroup(ctx, newGroup(t, 1, "web"), nil); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("duplicate name error = %v", err)
	}

	first, err := groups.ListHostGroups(ctx, 1, "", 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := groups.ListHostGroups(ctx, 1, first[0].ID, 1)
	if err != nil || len(second) != 1 || second[0].ID <= first[0].ID {
		t.Fatalf("second page = %+v, %v", second, err)
	}

	// Self and indirect cycles leave the group and the audit trail untouched.
	events := countRows(t, f, `SELECT COUNT(*) FROM audit_events`)
	top := create(1, "top", "all")
	for _, ref := range []string{"web", "all", "top"} {
		if _, err := groups.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
			WorkspaceID:      1,
			ID:               web.ID,
			ExpectedRevision: 1,
			Spec:             resource.HostGroupSpec{Includes: []string{ref}},
			Now:              time.Now(),
		}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("web includes %s error = %v", ref, err)
		}
	}
	if got, err := groups.GetHostGroup(ctx, 1, "web"); err != nil || got.Revision != 1 || len(got.Includes) != 0 {
		t.Fatalf("web after refused writes = %+v, %v", got, err)
	}
	if after := countRows(t, f, `SELECT COUNT(*) FROM audit_events`); after != events+1 {
		t.Fatalf("audit events = %d, want %d", after, events+1)
	}

	updated, err := groups.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
		WorkspaceID:      1,
		ID:               all.ID,
		ExpectedRevision: 1,
		Spec:             resource.HostGroupSpec{Description: "d", Selector: "role=x"},
		Now:              time.Now(),
	})
	if err != nil || updated.Revision != 2 || len(updated.Includes) != 0 {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if _, err := groups.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
		WorkspaceID:      1,
		ID:               all.ID,
		ExpectedRevision: 1,
		Spec:             resource.HostGroupSpec{Selector: "a"},
		Now:              time.Now(),
	}); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update error = %v", err)
	}

	if err := groups.DeleteHostGroup(ctx, 1, all.ID, 2); !errors.Is(err, resource.ErrHostGroupInUse) {
		t.Fatalf("delete included group error = %v", err)
	}
	if err := groups.DeleteHostGroup(ctx, 1, top.ID, 9); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale delete error = %v", err)
	}
	for _, group := range []struct {
		id       resource.ID
		revision uint64
	}{{top.ID, 1}, {all.ID, 2}, {web.ID, 1}} {
		if err := groups.DeleteHostGroup(ctx, 1, group.id, group.revision); err != nil {
			t.Fatalf("delete: %v", err)
		}
	}
	if left := countRows(t, f, `SELECT COUNT(*) FROM host_group_includes`); left != 0 {
		t.Fatalf("includes left = %d", left)
	}
	for action, want := range map[string]int{domain.AuditHostGroupCreated: 4, domain.AuditHostGroupUpdated: 1, domain.AuditHostGroupDeleted: 3} {
		// #nosec G202 -- action is a constant.
		if got := countRows(t, f, `SELECT COUNT(*) FROM audit_events WHERE action='`+action+`'`); got != want {
			t.Errorf("%s events = %d, want %d", action, got, want)
		}
	}

	// A write that cannot be audited leaves no row.
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events RENAME TO audit_events_gone`); err != nil {
		t.Fatal(err)
	}
	if err := groups.CreateHostGroup(ctx, newGroup(t, 1, "unaudited"), nil); err == nil {
		t.Fatal("create without an audit trail succeeded")
	}
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events_gone RENAME TO audit_events`); err != nil {
		t.Fatal(err)
	}
	if _, err := groups.GetHostGroup(ctx, 1, "unaudited"); !errors.Is(err, resource.ErrHostGroupNotFound) {
		t.Fatalf("unaudited group error = %v", err)
	}

	for i := range resource.MaxHostGroups {
		create(1, fmt.Sprintf("g%03d", i))
	}
	if err := groups.CreateHostGroup(ctx, newGroup(t, 1, "one-too-many"), nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("group over the limit error = %v", err)
	}
}

// Two writes that are each harmless but form a cycle together: exactly one
// may succeed.
func testHostGroupCycleRace(t *testing.T, f *fixture) {
	ctx := context.Background()
	groups := f.stores.ResourceHosts.(resource.HostGroupRepository)
	for round := range 10 {
		a, b := newGroup(t, 1, fmt.Sprintf("a%d", round)), newGroup(t, 1, fmt.Sprintf("b%d", round))
		for _, group := range []*resource.HostGroup{a, b} {
			if err := groups.CreateHostGroup(ctx, group, nil); err != nil {
				t.Fatal(err)
			}
		}
		var wait sync.WaitGroup
		start := make(chan struct{})
		results := make([]error, 2)
		for i, pair := range [][2]*resource.HostGroup{{a, b}, {b, a}} {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				_, results[i] = groups.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
					WorkspaceID:      1,
					ID:               pair[0].ID,
					ExpectedRevision: 1,
					Spec:             resource.HostGroupSpec{Includes: []string{pair[1].Name}},
					Now:              time.Now(),
				})
			}()
		}
		close(start)
		wait.Wait()
		succeeded := 0
		for _, err := range results {
			if err == nil {
				succeeded++
			} else if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("round %d: refused with %v", round, err)
			}
		}
		if succeeded != 1 {
			t.Fatalf("round %d: %d writes succeeded (%v), want 1", round, succeeded, results)
		}
	}
}
