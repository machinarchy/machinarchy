package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// enforcedAssignment is an assignment that catalogs and pauses can belong to.
func enforcedAssignment(t *testing.T, f *fixture, name string) *resource.ConfigAssignment {
	t.Helper()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	configuration := createConfiguration(t, repository, 1, name+"-configuration")
	assignment, err := resource.NewConfigAssignment(1, name, resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Mode: resource.ModeEnforce, Targets: domain.TargetRule{All: true}, MaxTargets: 5, LocalConvergence: true, LocalIntervalSeconds: 600,
		LocalWindowSeconds: 7200}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(context.Background(), assignment); err != nil {
		t.Fatal(err)
	}
	return assignment
}

// Two pauses at once are both counted: the second waits for the first (145.35).
func testTwoPausesKeepTheLimit(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite runs one write transaction at a time")
	}
	ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
	assignment := enforcedAssignment(t, f, "pauses-at-once")
	pauses := f.stores.ResourceHosts.(resource.ConfigEnforcementPauseRepository)
	create := func() error {
		pause, err := resource.NewConfigEnforcementPause(1, assignment.ID, resource.PauseWindow, "", now.Add(time.Hour), now.Add(2*time.Hour), "because", 1, 0, now)
		if err != nil {
			return err
		}
		return pauses.CreateConfigEnforcementPause(ctx, pause)
	}
	for range resource.MaxPausesPerAssignment - 1 {
		if err := create(); err != nil {
			t.Fatal(err)
		}
	}
	first, second := f.collide(t, 1, create, create)
	if first != nil || !errors.Is(second, resource.ErrInvalidResource) {
		t.Errorf("two pauses at once = %v and %v, want the second refused", first, second)
	}
	held, err := pauses.ListConfigEnforcementPauses(ctx, 1, assignment.ID, now)
	if err != nil || len(held) != resource.MaxPausesPerAssignment {
		t.Fatalf("the assignment holds %d pauses, %v; the limit is %d", len(held), err, resource.MaxPausesPerAssignment)
	}

	// Two who end the same pause: one of them did.
	end := func() error { return pauses.DeleteConfigEnforcementPause(ctx, 1, assignment.ID, held[0].ID) }
	first, second = f.collide(t, 1, end, end)
	if first != nil || !errors.Is(second, resource.ErrConfigEnforcementPauseNotFound) {
		t.Errorf("one pause ended twice at once = %v and %v, want the second not found", first, second)
	}
	resumed := 0
	for _, event := range auditEvents(t, f, 1) {
		if event.Action == domain.AuditConfigAssignmentEnforcementResumed {
			resumed++
		}
	}
	if resumed != 1 {
		t.Errorf("%d events say that the pause ended, want 1", resumed)
	}
}

// Each event names the role that was there before it, also when two owners
// change the role of one member at once.
func testTwoEnvironmentRolesAreAuditedInOrder(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite runs one write transaction at a time")
	}
	ctx, ws := context.Background(), domain.DefaultWorkspaceID
	f.member(t, "alice", domain.RoleOwner)
	bob := f.member(t, "bob", domain.RoleReader)
	environment := &domain.Environment{WorkspaceID: ws, Name: "roles-at-once"}
	if err := f.stores.Environments.CreateEnvironment(ctx, environment); err != nil {
		t.Fatal(err)
	}
	set := func(role domain.Role) func() error {
		return func() error {
			return f.stores.Users.SetMemberEnvironmentRole(ctx, ws, bob.ID, environment.ID, role)
		}
	}
	remove := func() error { return f.stores.Users.ClearMemberEnvironmentRole(ctx, ws, bob.ID, environment.ID) }
	check := func(name string, want ...string) {
		t.Helper()
		var got []string
		for _, event := range auditEvents(t, f, ws) {
			if event.Action == domain.AuditMemberEnvironmentRoleChanged {
				got = append(got, event.Details["previous_role"]+">"+event.Details["new_role"])
			}
		}
		if len(got) < len(want) {
			t.Fatalf("%s: events %v, want %v at the end", name, got, want)
		}
		for i, event := range got[len(got)-len(want):] {
			if event != want[i] {
				t.Errorf("%s: events %v, want %v at the end", name, got, want)
				return
			}
		}
	}
	if first, second := f.collide(t, ws, set(domain.RoleOperator), set(domain.RoleReader)); first != nil || second != nil {
		t.Fatalf("two roles at once = %v and %v", first, second)
	}
	check("set and set", "none>operator", "operator>reader")
	if first, second := f.collide(t, ws, set(domain.RoleOperator), remove); first != nil || second != nil {
		t.Fatalf("a role set and removed at once = %v and %v", first, second)
	}
	check("set and remove", "reader>operator", "operator>none")
}

// A catalog is made from one version of its assignment. While it is stored,
// the assignment cannot change: whoever was told that the change is done finds
// no catalog of the old version stored after it.
func testACatalogIsNotStoredAfterItsAssignmentChanged(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite runs one write transaction at a time")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	assignment := enforcedAssignment(t, f, "catalog-at-once")
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	catalogs := f.stores.ResourceHosts.(resource.ConfigCatalogRepository)
	now, host := time.Now().UTC().Truncate(time.Second), mustID(t)
	catalog := func(revision int64) *resource.ConfigCatalog {
		return &resource.ConfigCatalog{WorkspaceID: 1, AssignmentID: assignment.ID, HostID: host, CatalogID: "cat-1", AgentID: "agent-1",
			AssignmentVersion: 1, Revision: revision, IssuedAt: now, ExpiresAt: now.Add(2 * time.Hour), IntervalSeconds: 600, Envelope: []byte(`{}`)}
	}
	if err := catalogs.SaveConfigCatalog(ctx, catalog(1), nil); err != nil {
		t.Fatal(err)
	}
	// The stored catalog is held, so the next save stops after its check.
	hold, err := f.raw(t).BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	var holder, waiting int
	if err := hold.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM config_catalogs WHERE host_id=$1 FOR UPDATE`, string(host)).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() { saved <- catalogs.SaveConfigCatalog(ctx, catalog(2), nil) }()
	for waiting == 0 {
		if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, holder).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	changed := make(chan error, 1)
	go func() {
		next := *assignment
		next.MaxTargets, next.UpdatedAt = 6, now
		changed <- repository.UpdateConfigAssignment(ctx, &next, 1)
	}()
	select {
	case err := <-changed:
		_ = hold.Rollback()
		t.Fatalf("the assignment changed (%v) while a catalog of its old version was being stored; that save then answered %v", err, <-saved)
	case <-time.After(300 * time.Millisecond):
	}
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-saved; err != nil {
		t.Fatalf("save = %v", err)
	}
	if err := <-changed; err != nil {
		t.Fatalf("change = %v", err)
	}
	if err := catalogs.SaveConfigCatalog(ctx, catalog(3), nil); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("catalog of the replaced version = %v", err)
	}
}
