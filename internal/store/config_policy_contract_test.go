package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
)

// A revision published before modes existed only reports after the upgrade
// (ADR-092 §1).
func testUpgradeConfigPolicyMode(t *testing.T, f *fixture) {
	ctx := context.Background()
	parsed, err := resource.ParseConfigPolicyDocument([]byte("mode: enforce\nrules:\n  - {id: targets, check: max_targets, limit: 1}\n"))
	if err != nil {
		t.Fatal(err)
	}
	policy, first, err := resource.NewConfigPolicy(1, "kept-over-upgrade", parsed, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.(resource.ConfigPolicyRepository).CreateConfigPolicy(ctx, policy, first); err != nil {
		t.Fatal(err)
	}
	// Undo the migration, which leaves the row as an older release wrote it.
	for _, statement := range []string{`ALTER TABLE config_policy_revisions DROP COLUMN mode`,
		`DROP TABLE config_policy_decisions`, `DELETE FROM schema_migrations WHERE version = 43`} {
		if _, err := f.stores.DB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	upgraded, err := store.Open(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	got, err := upgraded.ResourceHosts.(resource.ConfigPolicyRepository).GetConfigPolicyRevision(ctx, 1, policy.ID, 1)
	if err != nil || got.Mode != resource.ConfigPolicyReport {
		t.Fatalf("revision after the upgrade = %+v, %v", got, err)
	}
}
