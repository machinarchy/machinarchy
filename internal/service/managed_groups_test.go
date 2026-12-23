package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A server that cannot evaluate a group's selector refuses the group instead of
// resolving it as if every Host had reported nothing.
func TestGroupResolutionNeedsItsStores(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	if _, err := f.service.CreateHostGroup(ctx, f.owner, "linux", resource.HostGroupSpec{Selector: "!facts.os"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateHostGroup(ctx, f.owner, "outer", resource.HostGroupSpec{Includes: []string{"linux"}}); err != nil {
		t.Fatal(err)
	}
	rule := domain.TargetRule{Groups: []string{"outer"}}
	check := func(why string) {
		t.Helper()
		if _, err := f.service.PreviewTargets(ctx, f.owner, rule); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("%s: preview = %v", why, err)
		}
		if _, err := f.service.ListHosts(ctx, f.owner, HostQuery{Group: "outer"}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("%s: list = %v", why, err)
		}
	}
	f.service.facts = nil
	check("no facts store")
	f.service.groups = nil
	check("no group store")
}
