package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// schemaOf is the last migration that a release shipped.
type schemaOf struct {
	release string
	schema  int
}

// The databases the upgrade test starts from: an older release, which stays,
// and the last one. lastRelease and newestMigration are raised by whoever adds
// a migration, in the same change; TestUpgradeBaselineIsTheLastRelease says to
// what. A release raises nothing: it adds no migration.
var (
	olderRelease = schemaOf{"0.38.2", 45}
	lastRelease  = schemaOf{"0.56.0", 56}
)

// newestMigration is the newest migration of this build. The next release ends
// at it, and a later migration then needs that number for lastRelease.
const newestMigration = 56

// baselineProblem says what to raise when the build has a migration that is not
// counted yet. released is the version Release Please wrote last. The release
// commit itself changes only that version, so it is never a problem alone: the
// first migration after it is.
func baselineProblem(last schemaOf, newest int, released string, shipped int) string {
	if shipped == newest {
		return ""
	}
	text := fmt.Sprintf("the newest migration is %d, not %d: set newestMigration to %d", shipped, newest, shipped)
	if released != last.release {
		text += fmt.Sprintf(`; release %s is newer than the baseline %s of the upgrade test: also set lastRelease to {"%s", %d}`,
			released, last.release, released, newest)
	}
	return text
}

func TestUpgradeBaselineIsTheLastRelease(t *testing.T) {
	raw, err := os.ReadFile("../../.github/release-please/manifest.stable.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]string
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest["."] == "" {
		t.Fatalf("no released version in %s: %v", raw, err)
	}
	for _, engine := range []string{"sqlite", "postgres"} {
		files, err := filepath.Glob("migrations/" + engine + "/*.up.sql")
		if err != nil || len(files) == 0 {
			t.Fatalf("no %s migrations: %v", engine, err)
		}
		number, _, _ := strings.Cut(filepath.Base(files[len(files)-1]), "_") // Glob sorts, the numbers have six digits
		shipped, err := strconv.Atoi(number)
		if err != nil {
			t.Fatal(err)
		}
		if problem := baselineProblem(lastRelease, newestMigration, manifest["."], shipped); problem != "" {
			t.Errorf("%s: %s", engine, problem)
		}
	}
	if lastRelease.schema > newestMigration {
		t.Errorf("lastRelease ends at %d, after the newest migration %d", lastRelease.schema, newestMigration)
	}
}

func TestBaselineProblem(t *testing.T) {
	last := schemaOf{"1.0.0", 10}
	for name, tc := range map[string]struct {
		released string
		shipped  int
		want     []string
	}{
		"nothing new":                    {"1.0.0", 11, nil},
		"the release itself":             {"1.1.0", 11, nil},
		"a migration before the release": {"1.0.0", 12, []string{"set newestMigration to 12"}},
		"a migration after the release":  {"1.1.0", 12, []string{"set newestMigration to 12", "release 1.1.0 is newer than the baseline 1.0.0", `set lastRelease to {"1.1.0", 11}`}},
	} {
		got := baselineProblem(last, 11, tc.released, tc.shipped)
		if (got == "") != (len(tc.want) == 0) {
			t.Errorf("%s: %q", name, got)
		}
		for _, part := range tc.want {
			if !strings.Contains(got, part) {
				t.Errorf("%s: %q does not say %q", name, got, part)
			}
		}
		if tc.released == last.release && strings.Contains(got, "lastRelease") {
			t.Errorf("%s: %q raises a baseline that is right", name, got)
		}
	}
}

// A database written by an earlier release, with data in it, is upgraded by
// this build and still serves that data (ADR-055). The schema is the real one:
// the embedded migrations up to that release, not a table-by-table
// undo like testUpgradeFromBaseline. The rows are written with SQL valid at
// that schema, so a later migration that reshapes a table has to carry them.
func TestUpgradeFromAnEarlierRelease(t *testing.T) {
	for _, engine := range availableEngines(t) {
		for _, from := range []schemaOf{olderRelease, lastRelease} {
			t.Run(engine+"/from "+from.release, func(t *testing.T) { testUpgradeFrom(t, engine, from.schema) })
		}
	}
}

func testUpgradeFrom(t *testing.T, engine string, schema int) {
	ctx := context.Background()
	f := newFixtureOf(t, engine, false)

	old := f.raw(t)
	old.SetMaxOpenConns(4) // the PostgreSQL migrator holds one connection for its advisory lock
	if err := store.MigrateUpTo(ctx, old, engine, schema); err != nil {
		t.Fatalf("build the schema of the earlier release: %v", err)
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
			t.Fatalf("write data as the earlier release: %v\n%s", err, statement)
		}
	}
	var latest int
	if err := old.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest != schema {
		t.Fatalf("schema version before the upgrade = %d, %v; want %d", latest, err, schema)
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
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest != newestMigration {
		t.Fatalf("schema version after the upgrade = %d, %v; want %d", latest, err, newestMigration)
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
}
