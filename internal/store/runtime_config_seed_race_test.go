package store_test

import (
	"context"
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
