package store_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
)

// Replicas starting together on an empty database all seed the runtime
// configuration. Every one gets revision 1, and it is audited once.
func TestConcurrentRuntimeConfigSeed(t *testing.T) {
	url := pgtest.URL(t)
	ctx := context.Background()
	stores, err := store.Open(ctx, store.Config{Engine: store.EnginePostgres, PostgresURL: url,
		EncryptionSecret: "seed-race-secret-long-enough-for-tests", MaxOpenConns: 16, MaxIdleConns: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	for round := range 5 {
		// Each round starts with no configuration.
		for _, statement := range []string{`DELETE FROM runtime_config_head`, `DELETE FROM runtime_config_revisions`} {
			if _, err := stores.DB.ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
		seeded := func() (n int) {
			if err := stores.DB.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, domain.AuditRuntimeConfigSeeded).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := seeded()
		const replicas = 8
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range replicas {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				revision, err := stores.RuntimeConfig.Seed(ctx, runtimeconfig.Defaults())
				if err != nil || revision.Revision != 1 || revision.Checksum == "" {
					t.Errorf("round %d: seed = %d, %v", round, revision.Revision, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if got := seeded() - before; got != 1 {
			t.Errorf("round %d: %d seed events, want 1", round, got)
		}
	}
}

// Replicas that start together on settings with the old host check default
// publish the new one once, and all of them start with it (ADR-114).
func TestConcurrentHostCheckDefaultReplacement(t *testing.T) {
	url := pgtest.URL(t)
	ctx := context.Background()
	stores, err := store.Open(ctx, store.Config{Engine: store.EnginePostgres, PostgresURL: url,
		EncryptionSecret: "seed-race-secret-long-enough-for-tests", MaxOpenConns: 16, MaxIdleConns: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()
	for _, statement := range []string{`DELETE FROM runtime_config_head`, `DELETE FROM runtime_config_revisions`} {
		if _, err := stores.DB.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	old := runtimeconfig.Defaults()
	old.Reconciliation.SSHHostCheckSeconds = 7 * 24 * 60 * 60
	if _, err := stores.RuntimeConfig.Seed(ctx, old); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for replica := range 8 {
		snapshots, err := runtimeconfig.NewSnapshotManager(stores.RuntimeConfig, fmt.Sprintf("replica-%d", replica), "api")
		if err != nil {
			t.Fatal(err)
		}
		service, err := runtimeconfig.NewService(stores.RuntimeConfig, snapshots)
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
				t.Errorf("replica %d: %v", replica, err)
				return
			}
			snapshot, _ := service.Snapshot()
			if snapshot.Revision.Revision != 2 || snapshot.Revision.Config.Reconciliation.SSHHostCheckSeconds != 600 {
				t.Errorf("replica %d started with %+v", replica, snapshot.Revision)
			}
		}()
	}
	close(start)
	wg.Wait()
	if current, err := stores.RuntimeConfig.Current(ctx); err != nil || current.Revision != 2 {
		t.Fatalf("current = %d, %v", current.Revision, err)
	}
}
