package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testHostAllowList(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostAllowListRepository)
	host, err := resource.NewHost(1, 0, "allow-list", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	id := host.Metadata.ID
	missing := func(workspaceID domain.WorkspaceID) {
		t.Helper()
		if _, err := repository.GetHostAllowList(ctx, workspaceID, id); !errors.Is(err, resource.ErrHostAllowListNotFound) {
			t.Fatalf("get in workspace %d = %v", workspaceID, err)
		}
	}
	missing(1)
	list := resource.NewHostAllowList(1, id, 1, true, "# note\nexecutor.probe\n\n  config.apply file /etc/motd \nbad\x00line\n", time.Now().UTC())
	if want := []string{"executor.probe", "config.apply file /etc/motd"}; !slices.Equal(list.Lines, want) {
		t.Fatalf("lines = %q", list.Lines)
	}
	get := func() *resource.HostAllowList {
		t.Helper()
		got, err := repository.GetHostAllowList(ctx, 1, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := repository.SaveHostAllowList(ctx, list); err != nil {
		t.Fatal(err)
	}
	if got := get(); !got.Service || got.HostGeneration != 1 || !got.SeenAt.Equal(list.SeenAt) || !slices.Equal(got.Lines, list.Lines) {
		t.Fatalf("get = %+v", got)
	}
	// An empty list is one that was seen, too.
	empty := resource.NewHostAllowList(1, id, 2, false, "", list.SeenAt.Add(time.Second))
	if err := repository.SaveHostAllowList(ctx, empty); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.Service || got.HostGeneration != 2 || len(got.Lines) != 0 {
		t.Fatalf("get = %+v", got)
	}
	missing(2)
	other := list
	other.WorkspaceID = 2
	if err := repository.SaveHostAllowList(ctx, other); err != nil {
		t.Fatal(err)
	}
	missing(2)
	bad := list
	bad.HostGeneration = 0
	if err := repository.SaveHostAllowList(ctx, bad); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("no generation = %v", err)
	}
	// A removed Host takes its list with it, and one that is gone gets none.
	if err := f.stores.ResourceHosts.DeleteHost(ctx, 1, id, host.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	missing(1)
	if err := repository.SaveHostAllowList(ctx, list); err != nil {
		t.Fatal(err)
	}
	missing(1)
}

// The environments of a set of Hosts, and nothing of another workspace.
func testHostEnvironments(t *testing.T, f *fixture) {
	ctx := context.Background()
	var ids []resource.ID
	for _, name := range []string{"environments-a", "environments-b"} {
		host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, host.Metadata.ID)
	}
	first, err := f.stores.ResourceHosts.GetHost(ctx, 1, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	gone := resource.ID("11111111-1111-4111-8111-111111111111")
	got, err := f.stores.ResourceHosts.HostEnvironments(ctx, 1, append([]resource.ID{gone, ids[0]}, ids...))
	if want := first.Metadata.EnvironmentID; err != nil || len(got) != 2 || got[ids[0]] != want || got[ids[1]] != want {
		t.Fatalf("environments = %v, %v; want %d for both", got, err, want)
	}
	for _, workspace := range []domain.WorkspaceID{2, 1} {
		asked := ids
		if workspace == 1 {
			asked = nil
		}
		if got, err := f.stores.ResourceHosts.HostEnvironments(ctx, workspace, asked); err != nil || len(got) != 0 {
			t.Fatalf("workspace %d, %d IDs = %v, %v", workspace, len(asked), got, err)
		}
	}
}
