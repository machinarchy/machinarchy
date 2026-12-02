package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testHostFacts(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.Operations.(resource.HostFactsRepository)
	host, err := resource.NewHost(1, 0, "facts", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	id := host.Metadata.ID
	get := func() (*resource.HostFacts, error) { return repository.GetHostFacts(ctx, 1, id) }
	if _, err := get(); !errors.Is(err, resource.ErrHostFactsNotFound) {
		t.Fatalf("facts of a new Host = %v, want ErrHostFactsNotFound", err)
	}

	at := time.Now().UTC().Add(-time.Hour)
	first := resource.HostFacts{WorkspaceID: 1, HostID: id, CollectedAt: at, OSPlatform: "linux", OSName: "Debian",
		OSVersion: "13", Kernel: "6.12", Architecture: "amd64", LogicalCPUs: 8,
		Memory: &resource.Capacity{TotalBytes: 1 << 34, AvailableBytes: 1 << 33},
		RootFS: &resource.Capacity{TotalBytes: 1 << 40, AvailableBytes: 1 << 39},
		Disks:  []resource.Disk{{Mount: "/data", Device: "/dev/sdb1", Filesystem: "xfs", TotalBytes: 1 << 40, AvailableBytes: 1}},
		Interfaces: []resource.NetworkInterface{{Name: "eth0", MAC: "02:00:00:00:00:01", Up: true,
			Addresses: []string{"10.0.0.5/24", "2001:db8::5/64"}}, {Name: "eth1"}}}
	save := func(facts resource.HostFacts) {
		t.Helper()
		if err := repository.SaveHostFacts(ctx, facts); err != nil {
			t.Fatal(err)
		}
	}
	want := func(expected resource.HostFacts, why string) {
		t.Helper()
		got, err := get()
		if err != nil || !reflect.DeepEqual(*got, expected) {
			t.Fatalf("%s: facts = %+v, %v; want %+v", why, got, err, expected)
		}
	}
	save(first)
	want(first, "first save")

	same, older := first, first
	same.Kernel = "changed"
	older.Kernel, older.CollectedAt = "older", at.Add(-time.Second)
	save(same)
	save(older)
	want(first, "repeated and older facts")

	newer := first
	newer.CollectedAt, newer.Kernel, newer.Memory = at.Add(time.Second), "6.13", nil
	save(newer)
	want(newer, "newer facts")

	invalid := newer
	invalid.CollectedAt, invalid.LogicalCPUs = at.Add(time.Minute), 0
	if err := repository.SaveHostFacts(ctx, invalid); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("invalid facts = %v", err)
	}

	// Another workspace neither writes nor reads them.
	foreign := newer
	foreign.WorkspaceID, foreign.CollectedAt = f.newWorkspace(t, "facts-other"), at.Add(time.Minute)
	foreign.Kernel = "foreign"
	save(foreign)
	want(newer, "facts from another workspace")
	if _, err := repository.GetHostFacts(ctx, foreign.WorkspaceID, id); !errors.Is(err, resource.ErrHostFactsNotFound) {
		t.Fatalf("read from another workspace = %v", err)
	}

	listed, err := repository.ListHostFacts(ctx, 1, []resource.ID{id, "absent"})
	if err != nil || len(listed) != 1 || !reflect.DeepEqual(*listed[id], newer) {
		t.Fatalf("listed facts = %+v, %v", listed, err)
	}
	for name, ids := range map[string][]resource.ID{"no IDs": nil, "unknown ID": {"absent"}} {
		if got, err := repository.ListHostFacts(ctx, 1, ids); err != nil || len(got) != 0 {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	if got, err := repository.ListHostFacts(ctx, foreign.WorkspaceID, []resource.ID{id}); err != nil || len(got) != 0 {
		t.Fatalf("list from another workspace = %+v, %v", got, err)
	}
	if _, err := repository.ListHostFacts(ctx, 1, make([]resource.ID, resource.MaxPageSize+1)); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("unbounded list = %v", err)
	}

	stored, err := f.stores.ResourceHosts.GetHost(ctx, 1, id)
	if err != nil || stored.Metadata.Generation != host.Metadata.Generation || stored.Metadata.Revision != host.Metadata.Revision ||
		!reflect.DeepEqual(stored.Spec, host.Spec) {
		t.Fatalf("saving facts changed the Host: %+v, %v", stored, err)
	}

	if err := f.stores.ResourceHosts.DeleteHost(ctx, 1, id, stored.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := get(); !errors.Is(err, resource.ErrHostFactsNotFound) {
		t.Fatalf("facts after Host deletion = %v", err)
	}
	save(newer) // a late result for a deleted Host is dropped
	if _, err := get(); !errors.Is(err, resource.ErrHostFactsNotFound) {
		t.Fatalf("facts of a deleted Host were stored: %v", err)
	}
}

// A database that has only the baseline gains the later migrations and keeps
// its data.
func testBaselineUpgrade(t *testing.T, f *fixture) {
	ctx := context.Background()
	host, err := resource.NewHost(1, 0, "kept", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{`DROP TABLE managed_host_facts`, `ALTER TABLE agents DROP COLUMN client_cert`, `ALTER TABLE operation_agent_commands DROP COLUMN binding_ns`, `DELETE FROM schema_migrations WHERE version > 1`} {
		if _, err := f.stores.DB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := f.stores.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if _, err := f.stores.ResourceHosts.GetHost(ctx, 1, host.Metadata.ID); err != nil {
		t.Fatalf("Host after upgrade: %v", err)
	}
	repository := f.stores.Operations.(resource.HostFactsRepository)
	if err := repository.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: 1, HostID: host.Metadata.ID, CollectedAt: time.Now().UTC(),
		OSPlatform: "linux", Architecture: "arm64", LogicalCPUs: 1}); err != nil {
		t.Fatalf("save facts after upgrade: %v", err)
	}
	if count := countMigrations(t, f); count != 4 {
		t.Fatalf("applied migrations = %d, want 4", count)
	}
}
