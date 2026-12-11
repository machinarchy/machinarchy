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

func testConfigCatalogs(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	catalogs := f.stores.ResourceHosts.(resource.ConfigCatalogRepository)
	web := createConfiguration(t, repository, 1, "web-catalogs")
	assignment, err := resource.NewConfigAssignment(1, "catalogued", resource.ConfigAssignmentSpec{ConfigurationID: web.ID, Revision: 1, Mode: resource.ModeEnforce,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5, LocalConvergence: true, LocalIntervalSeconds: 600, LocalWindowSeconds: 7200}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.GetConfigAssignment(ctx, 1, string(assignment.ID))
	if err != nil || !stored.LocalConvergence || stored.LocalIntervalSeconds != 600 || stored.LocalWindowSeconds != 7200 {
		t.Fatalf("assignment = %+v, %v", stored, err)
	}

	host := mustID(t)
	now := time.Now().UTC().Truncate(time.Second)
	catalog := &resource.ConfigCatalog{WorkspaceID: 1, AssignmentID: assignment.ID, HostID: host, CatalogID: "cat-1", AgentID: "agent-1",
		AssignmentVersion: assignment.ResourceVersion, Revision: 1, IssuedAt: now, ExpiresAt: now.Add(2 * time.Hour), IntervalSeconds: 600,
		ExcludedItems: []string{"key"}, Envelope: []byte(`{"signed":"envelope"}`)}
	if _, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, host); !errors.Is(err, resource.ErrConfigCatalogNotFound) {
		t.Fatalf("catalog before it was issued = %v", err)
	}
	if err := catalogs.SaveConfigCatalog(ctx, catalog, nil); err != nil {
		t.Fatal(err)
	}
	got, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, host)
	if err != nil || got.Revision != 1 || got.AgentID != "agent-1" || !got.ExpiresAt.Equal(catalog.ExpiresAt) || !slices.Equal(got.ExcludedItems, []string{"key"}) ||
		string(got.Envelope) != string(catalog.Envelope) {
		t.Fatalf("catalog = %+v, %v", got, err)
	}

	// Only a higher revision replaces it.
	if err := catalogs.SaveConfigCatalog(ctx, catalog, nil); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("the same revision again = %v", err)
	}
	next := *catalog
	next.Revision, next.ExcludedItems = 2, nil
	if err := catalogs.SaveConfigCatalog(ctx, &next, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, host); got.Revision != 2 || len(got.ExcludedItems) != 0 {
		t.Fatalf("replaced catalog = %+v", got)
	}

	// A catalog made from an older version of the assignment is refused.
	old := next
	old.Revision, old.AssignmentVersion = 3, assignment.ResourceVersion+1
	if err := catalogs.SaveConfigCatalog(ctx, &old, nil); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("catalog of another assignment version = %v", err)
	}
	if listed, err := catalogs.ListConfigCatalogs(ctx, 1, assignment.ID); err != nil || len(listed) != 1 {
		t.Fatalf("catalogs = %+v, %v", listed, err)
	}
	other := f.newWorkspace(t, "other-catalogs")
	if listed, err := catalogs.ListConfigCatalogs(ctx, other, assignment.ID); err != nil || len(listed) != 0 {
		t.Fatalf("another workspace's catalogs = %+v, %v", listed, err)
	}

	if err := repository.DeleteConfigAssignment(ctx, 1, assignment.ID, assignment.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM config_catalogs`); n != 0 {
		t.Fatalf("%d catalogs outlived their assignment", n)
	}
}
