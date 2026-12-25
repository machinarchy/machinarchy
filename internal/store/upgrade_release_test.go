package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// previousReleaseSchema is the last migration the previous release shipped:
// v0.38.2 ends at 000045_secret_workspace. Raise it when a release is cut
// (J3, 88.5): the migrations above it are then the ones a database written by
// that release has to go through.
const previousReleaseSchema = 45

// A database written by the previous release, with data in it, is upgraded by
// this build and still serves that data (ADR-055). The schema is the real one:
// the embedded migrations up to the previous release, not a table-by-table
// undo like testUpgradeFromBaseline. The rows are written with SQL valid at
// that schema, so a later migration that reshapes a table has to carry them.
func TestUpgradeFromThePreviousRelease(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			f := newFixtureOf(t, engine, false)

			old := f.raw(t)
			old.SetMaxOpenConns(4) // the PostgreSQL migrator holds one connection for its advisory lock
			if err := store.MigrateUpTo(ctx, old, engine, previousReleaseSchema); err != nil {
				t.Fatalf("build the schema of the previous release: %v", err)
			}
			const created = "2026-12-01T00:00:00Z"
			for _, statement := range []string{
				`INSERT INTO users (id, username, email, password_hash, created_at) VALUES (100, 'upgraded-owner', 'upgraded@example.test', 'hash', '` + created + `')`,
				`INSERT INTO workspace_memberships (workspace_id, user_id, role, created_at) VALUES (1, 100, 'owner', '` + created + `')`,
				`INSERT INTO managed_hosts (id, workspace_id, name, desired_presence, generation, revision, phase, created_at, updated_at)
					VALUES ('0194a000-0000-7000-8000-000000000001', 1, 'before-upgrade', 'Managed', 1, 1, 'Active', '` + created + `', '` + created + `')`,
				`INSERT INTO operations (id, workspace_id, task_name, state, revision, spec_encrypted, created_at)
					VALUES ('op-before-upgrade', 1, 'system.facts', 'Succeeded', 1, 'sealed', '` + created + `')`,
			} {
				if _, err := old.ExecContext(ctx, statement); err != nil {
					t.Fatalf("write data as the previous release: %v\n%s", err, statement)
				}
			}
			var latest int
			if err := old.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest != previousReleaseSchema {
				t.Fatalf("schema version before the upgrade = %d, %v; want %d", latest, err, previousReleaseSchema)
			}
			_ = old.Close()

			f.open(t) // this build: applies every later migration
			defer func() { _ = f.stores.Close() }()

			user, err := f.stores.Users.GetUserByUsername(ctx, "upgraded-owner")
			if err != nil || user.Email != "upgraded@example.test" || string(user.Role) != "owner" {
				t.Fatalf("user after the upgrade = %+v, %v", user, err)
			}
			// Nobody is known to have set up the accounts from before (ADR-122 §6).
			if grants, err := f.stores.MemberGrants.ListMemberGrants(ctx, 1, time.Time{}); err != nil || len(grants) != 0 {
				t.Fatalf("member grants after the upgrade = %+v, %v; want none", grants, err)
			}
			if first, err := f.stores.MemberGrants.FirstAccountCreatedAt(ctx); err != nil || first.Format(time.RFC3339) != created {
				t.Fatalf("first account after the upgrade = %s, %v; want %s", first, err, created)
			}
			host, err := f.stores.ResourceHosts.GetHost(ctx, 1, "0194a000-0000-7000-8000-000000000001")
			if err != nil || host.Metadata.Name != "before-upgrade" {
				t.Fatalf("host after the upgrade = %+v, %v", host, err)
			}
			var operations int
			if err := f.stores.DB.QueryRowContext(ctx, `SELECT count(*) FROM operations WHERE id = 'op-before-upgrade' AND state = 'Succeeded'`).Scan(&operations); err != nil || operations != 1 {
				t.Fatalf("operation after the upgrade: %d, %v", operations, err)
			}
			if err := f.stores.DB.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest < previousReleaseSchema {
				t.Fatalf("schema version after the upgrade = %d, %v", latest, err)
			}

			// It serves new work on top of the old data, not only reads.
			fresh, err := resource.NewHost(1, 0, "after-upgrade", nil, resource.HostSpec{}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := f.stores.ResourceHosts.CreateHost(ctx, fresh); err != nil {
				t.Fatalf("create a Host after the upgrade: %v", err)
			}
			if _, err := f.stores.Users.CreateUser(ctx, "after-upgrade", "after@example.test", "hash"); err != nil {
				t.Fatalf("create a user after the upgrade: %v", err)
			}
		})
	}
}
