package store_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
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
	// The list and the state are the stored catalog without its signed bytes.
	want, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, host)
	if err != nil || len(want.Envelope) == 0 {
		t.Fatalf("catalog = %+v, %v", want, err)
	}
	want.Envelope = []byte{}
	if listed, err := catalogs.ListConfigCatalogs(ctx, 1, assignment.ID); err != nil || !reflect.DeepEqual(listed, []resource.ConfigCatalog{*want}) {
		t.Fatalf("catalogs = %+v, %v", listed, err)
	}
	if state, err := catalogs.GetConfigCatalogState(ctx, 1, assignment.ID, host); err != nil || !reflect.DeepEqual(state, want) {
		t.Fatalf("state = %+v, %v", state, err)
	}
	if _, err := catalogs.GetConfigCatalogState(ctx, 1, assignment.ID, mustID(t)); !errors.Is(err, resource.ErrConfigCatalogNotFound) {
		t.Fatalf("state of a Host without a catalog = %v", err)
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

// The newest run of each Host is the first of that Host when all runs are read
// by Host, newest first, and carries what all of them dropped.
func testLatestConfigLocalRuns(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	catalogs := f.stores.ResourceHosts.(resource.ConfigCatalogRepository)
	configuration := createConfiguration(t, repository, 1, "latest-runs")
	db := f.raw(t)
	now := time.Now().UTC().Truncate(time.Second)
	var ids []resource.ID
	for _, name := range []string{"latest-runs", "latest-runs-other"} {
		assignment, err := resource.NewConfigAssignment(1, name, resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
			Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 1, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, assignment.ID)
	}
	type stored struct {
		host, operation string
		at              time.Time
		dropped         int
	}
	var runs []stored
	for host := range 7 {
		for run := range 1 + 3*host {
			// Every other pair ends at the same moment, so the operation decides.
			at := now.Add(time.Duration(run/2) * time.Minute)
			runs = append(runs, stored{fmt.Sprintf("host-%d", host), fmt.Sprintf("op-%d-%02d", host, (run*7)%23), at, run % 3})
		}
	}
	insert := func(assignment resource.ID, prefix string, r stored) {
		t.Helper()
		n := 0
		query := `INSERT INTO config_local_runs(agent_id,operation_id,workspace_id,assignment_id,host_id,catalog_revision,status,code,items,
			dropped_results,catalog_suspended,completed_at,received_at) VALUES(?,?,1,?,?,3,'succeeded','',?,?,1,?,?)`
		if f.engine == "postgres" {
			query = bindDollar(query, &n)
		}
		at := r.at.Format(time.RFC3339Nano)
		if _, err := db.ExecContext(ctx, query, prefix+r.host, r.operation, string(assignment), r.host,
			`[{"id":"`+r.operation+`","status":"changed"}]`, r.dropped, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range runs {
		insert(ids[0], "agent-", r)
		r.at, r.dropped = r.at.Add(time.Hour), 9
		insert(ids[1], "other-", r)
	}

	slices.SortFunc(runs, func(a, b stored) int {
		return cmp.Or(cmp.Compare(a.host, b.host), b.at.Compare(a.at), cmp.Compare(b.operation, a.operation))
	})
	var want []resource.ConfigLocalRun
	for _, r := range runs {
		if len(want) == 0 || string(want[len(want)-1].HostID) != r.host {
			want = append(want, resource.ConfigLocalRun{AgentID: "agent-" + r.host, OperationID: r.operation, WorkspaceID: 1, AssignmentID: ids[0],
				HostID: resource.ID(r.host), CatalogRevision: 3, Status: "succeeded", CatalogSuspended: true, CompletedAt: r.at, ReceivedAt: r.at,
				Items: []resource.ConfigLocalItem{{ID: r.operation, Status: "changed"}}})
		}
		want[len(want)-1].DroppedResults += r.dropped
	}
	if got, err := catalogs.ListLatestConfigLocalRuns(ctx, 1, ids[0]); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("latest runs = %+v, %v\nwant %+v", got, err, want)
	}
	if got, err := catalogs.ListLatestConfigLocalRuns(ctx, f.newWorkspace(t, "latest-runs-elsewhere"), ids[0]); err != nil || len(got) != 0 {
		t.Fatalf("another workspace's runs = %+v, %v", got, err)
	}
}
