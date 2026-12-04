package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testHostExecutor(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostExecutorRepository)
	host, err := resource.NewHost(1, 0, "executor", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	id := host.Metadata.ID
	if _, err := repository.GetHostExecutor(ctx, 1, id); !errors.Is(err, resource.ErrHostExecutorNotFound) {
		t.Fatalf("new Host = %v", err)
	}
	record := resource.HostExecutor{WorkspaceID: 1, HostID: id, HostGeneration: 1, State: resource.ExecutorInstalled,
		Version: "1.0.0", Protocol: 1, CheckedAt: time.Now().UTC()}
	save := func(r resource.HostExecutor, want bool) {
		t.Helper()
		if changed, err := repository.SaveHostExecutor(ctx, r); err != nil || changed != want {
			t.Fatalf("save %+v = %v, %v; want %v", r, changed, err, want)
		}
	}
	save(record, true)
	save(record, false)
	record.Version = "1.0.1"
	save(record, true)
	got, err := repository.GetHostExecutor(ctx, 1, id)
	if err != nil || got.Version != "1.0.1" || got.State != resource.ExecutorInstalled || got.Protocol != 1 || !got.CheckedAt.Equal(record.CheckedAt) {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repository.GetHostExecutor(ctx, 2, id); !errors.Is(err, resource.ErrHostExecutorNotFound) {
		t.Fatalf("another workspace = %v", err)
	}
	// Another workspace and a Host that is gone store nothing.
	other := record
	other.WorkspaceID = 2
	save(other, false)
	gone := record
	if gone.HostID, err = resource.NewResourceID(); err != nil {
		t.Fatal(err)
	}
	save(gone, false)
	bad := record
	bad.State = "other"
	if _, err := repository.SaveHostExecutor(ctx, bad); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("unknown state = %v", err)
	}
}
