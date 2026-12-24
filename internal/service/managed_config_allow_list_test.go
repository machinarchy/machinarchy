package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigAllowListOfAnAssignment(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 3)
		assignment := assign(t, f, "motd", domain.TargetRule{Include: []string{string(hosts[0]), string(hosts[1])}}, "motd")

		for _, ref := range []string{assignment.Name, string(assignment.ID)} {
			view, err := f.service.GetConfigAllowList(ctx, f.reader, ref)
			if err != nil {
				t.Fatal(err)
			}
			if view.AssignmentID != assignment.ID || view.Revision != 1 || len(view.Hosts) != 2 || view.Hosts[0].Name != "web-a" || view.Hosts[1].Name != "web-b" {
				t.Fatalf("view = %+v", view)
			}
			if want := []string{"config.observe file /etc/motd", "config.apply file /etc/motd"}; !slices.Equal(view.Lines, want) {
				t.Fatalf("lines = %q, want %q", view.Lines, want)
			}
		}

		if _, err := f.service.GetConfigAllowList(ctx, f.reader, "nothing"); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Fatalf("unknown assignment: %v", err)
		}
		if _, err := f.service.GetConfigAllowList(ctx, domain.Principal{}, assignment.Name); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("nobody: %v", err)
		}
	})
}
