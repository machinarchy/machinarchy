package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testHostPackages(t *testing.T, f *fixture) {
	ctx := context.Background()
	host, err := resource.NewHost(1, 0, "inventoried", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	id := host.Metadata.ID
	repository := f.stores.Operations.(resource.HostPackagesRepository)
	if _, err := repository.GetHostPackages(ctx, 1, id); !errors.Is(err, resource.ErrHostPackagesNotFound) {
		t.Fatalf("before any inventory: %v", err)
	}
	now := time.Now().UTC().Add(-time.Hour)
	// The protocol's most packages, across many insert batches.
	var many []resource.HostPackage
	for i := range 5000 {
		many = append(many, resource.HostPackage{Name: fmt.Sprintf("p%04d", i), Version: "1.0+b1~x", Architecture: "amd64"})
	}
	save := func(workspace domain.WorkspaceID, at time.Time, truncated bool, packages []resource.HostPackage) {
		t.Helper()
		if err := repository.SaveHostPackages(ctx, resource.HostPackages{WorkspaceID: workspace, HostID: id, CollectedAt: at,
			Manager: "dpkg", Truncated: truncated, Packages: packages}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(step string, at time.Time, truncated bool, packages []resource.HostPackage) {
		t.Helper()
		got, err := repository.GetHostPackages(ctx, 1, id)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got.Manager != "dpkg" || !got.CollectedAt.Equal(at) || got.Truncated != truncated || !slices.Equal(got.Packages, packages) {
			t.Fatalf("%s: inventory of %s, truncated %v, %d packages", step, got.CollectedAt, got.Truncated, len(got.Packages))
		}
	}
	save(1, now, true, many)
	expect("first", now, true, many)

	// A newer inventory replaces the whole; repeated entries are stored once.
	a, a32 := resource.HostPackage{Name: "a", Version: "1"}, resource.HostPackage{Name: "a", Version: "1", Architecture: "i386"}
	later := now.Add(time.Minute)
	save(1, later, false, []resource.HostPackage{a32, a, a32})
	expect("replaced", later, false, []resource.HostPackage{a, a32})
	save(1, now, true, many)
	save(1, later, true, many)
	expect("older and repeated", later, false, []resource.HostPackage{a, a32})

	// Another workspace neither writes nor reads it, and an empty inventory is
	// refused.
	save(2, later.Add(time.Minute), true, many)
	expect("other workspace", later, false, []resource.HostPackage{a, a32})
	if _, err := repository.GetHostPackages(ctx, 2, id); !errors.Is(err, resource.ErrHostPackagesNotFound) {
		t.Fatalf("read from another workspace: %v", err)
	}
	if err := repository.SaveHostPackages(ctx, resource.HostPackages{WorkspaceID: 1, HostID: id, CollectedAt: later.Add(time.Hour / 2),
		Manager: "dpkg"}); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("empty inventory: %v", err)
	}
	expect("after refusals", later, false, []resource.HostPackage{a, a32})

	// A selection holds the named packages only, matched exactly, and a Host
	// that lists none of them is still known to have an inventory.
	selections := func(workspace domain.WorkspaceID, names ...string) map[resource.ID]*resource.PackageSelection {
		t.Helper()
		got, err := repository.ListPackageSelections(ctx, workspace, []resource.ID{id, "00000000-0000-4000-8000-00000000dead"}, names)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := selections(1, "a", "p0001")
	if len(got) != 1 || got[id] == nil || got[id].Truncated || len(got[id].Installed) != 1 || len(got[id].Installed["a"]) != 2 {
		t.Fatalf("selection = %+v", got[id])
	}
	if got := selections(1, "A"); len(got) != 1 || len(got[id].Installed) != 0 {
		t.Fatalf("no listed name = %+v", got[id])
	}
	if got := selections(2, "a"); len(got) != 0 {
		t.Fatalf("selection from another workspace = %d", len(got))
	}
	save(1, later.Add(time.Minute), true, []resource.HostPackage{a})
	if got := selections(1, "a"); !got[id].Truncated {
		t.Fatal("selection does not report truncation")
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, 1, id, host.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetHostPackages(ctx, 1, id); !errors.Is(err, resource.ErrHostPackagesNotFound) {
		t.Fatalf("after Host deletion: %v", err)
	}
}
