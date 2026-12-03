package store_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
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

// History gains an entry per change only, stays bounded per Host, and pruning
// keeps each Host's newest entry.
func testHostFactsHistory(t *testing.T, f *fixture) {
	ctx := context.Background()
	latest := f.stores.Operations.(resource.HostFactsRepository)
	repository := f.stores.Operations.(resource.HostFactsHistoryRepository)
	newHost := func(name string) resource.ID {
		t.Helper()
		host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		return host.Metadata.ID
	}
	start := time.Now().UTC().Add(-1000 * time.Hour).Truncate(time.Second)
	save := func(id resource.ID, hour int, kernel string, available uint64) {
		t.Helper()
		if err := latest.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: 1, HostID: id,
			CollectedAt: start.Add(time.Duration(hour) * time.Hour), OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 1,
			Kernel: kernel, Memory: &resource.Capacity{TotalBytes: 100, AvailableBytes: available}}); err != nil {
			t.Fatal(err)
		}
	}
	kernels := func(workspace int, id resource.ID) []string {
		t.Helper()
		history, err := repository.ListHostFactsHistory(ctx, workspace, id)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, entry := range history {
			got = append(got, entry.Kernel)
		}
		return got
	}
	id, other := newHost("history"), newHost("history-other")
	save(id, 1, "a", 10)
	save(id, 2, "a", 20) // only available bytes differ
	save(id, 3, "b", 20)
	save(id, 2, "stale", 20)
	save(id, 4, "a", 20) // back to an earlier state is a change
	save(other, 1, "only", 1)
	if got := kernels(1, id); !reflect.DeepEqual(got, []string{"a", "b", "a"}) {
		t.Fatalf("history = %v", got)
	}
	history, err := repository.ListHostFactsHistory(ctx, 1, id)
	if err != nil || !history[2].CollectedAt.Equal(start.Add(time.Hour)) || history[2].Memory.AvailableBytes != 10 {
		t.Fatalf("first entry = %+v, %v; want the first observation of that state", history, err)
	}
	if got := kernels(f.newWorkspace(t, "history-foreign"), id); len(got) != 0 {
		t.Fatalf("history from another workspace = %v", got)
	}

	// Everything is older than the cutoff: only the newest of each Host stays,
	// a batch at a time.
	for _, want := range []int64{1, 1, 0} {
		if n, err := repository.PruneHostFactsHistory(ctx, time.Now(), 1); err != nil || n != want {
			t.Fatalf("pruned = %d, %v; want %d", n, err, want)
		}
	}
	if got, kept := kernels(1, id), kernels(1, other); !reflect.DeepEqual(got, []string{"a"}) || !reflect.DeepEqual(kept, []string{"only"}) {
		t.Fatalf("after pruning = %v and %v", got, kept)
	}

	for i := range resource.MaxFactHistoryPerHost + 3 {
		save(id, 10+i, strconv.Itoa(i), 1)
	}
	got := kernels(1, id)
	if len(got) != resource.MaxFactHistoryPerHost || got[0] != strconv.Itoa(resource.MaxFactHistoryPerHost+2) || got[len(got)-1] != "3" {
		t.Fatalf("bounded history = %d entries: %v", len(got), got)
	}
	if n, err := repository.PruneHostFactsHistory(ctx, start, 100); err != nil || n != 0 {
		t.Fatalf("pruned newer entries: %d, %v", n, err)
	}

	host, err := f.stores.ResourceHosts.GetHost(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, 1, id, host.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if got := kernels(1, id); len(got) != 0 {
		t.Fatalf("history after Host deletion = %v", got)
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
	for _, statement := range []string{`DROP INDEX operations_schedule_firing`, `ALTER TABLE operations DROP COLUMN schedule_id`, `ALTER TABLE operations DROP COLUMN scheduled_for`, `DROP TABLE schedules`, `ALTER TABLE operation_targets DROP COLUMN attempts`, `DROP INDEX operations_idempotency_key`, `ALTER TABLE operations DROP COLUMN idempotency_key`, `ALTER TABLE operations DROP COLUMN request_sealed`, `DROP TABLE host_group_includes`, `DROP TABLE host_groups`, `DROP TABLE managed_host_packages`, `DROP TABLE managed_host_inventories`, `ALTER TABLE operations DROP COLUMN capability`, `DROP TABLE managed_host_facts`, `DROP TABLE managed_host_fact_history`, `ALTER TABLE agents DROP COLUMN client_cert`, `ALTER TABLE operation_agent_commands DROP COLUMN binding_ns`, `DELETE FROM schema_migrations WHERE version > 1`} {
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
	if err := f.stores.ResourceHosts.(resource.HostGroupRepository).CreateHostGroup(ctx, newGroup(t, 1, "after-upgrade"), nil); err != nil {
		t.Fatalf("create group after upgrade: %v", err)
	}
	if count := countMigrations(t, f); count != 10 {
		t.Fatalf("applied migrations = %d, want 10", count)
	}
}
