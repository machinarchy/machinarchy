package bootstrap

import (
	"context"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// Every process that opens the database has the limits, also a Control Manager,
// which serves no requests (145.30).
func TestEveryProcessLimitsItsDatabaseWaits(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		if engine != bootconfig.Postgres {
			t.Skip("SQLite has no such limits")
		}
		for name, open := range map[string]runtimeOpener{"api": Open, "control manager": OpenControlManager} {
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				cfg := testConfig("")
				cfg.Database = engineDatabase(t, engine)
				runtime, err := open(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = runtime.Close() }()
				for setting, want := range map[string]string{"statement_timeout": "20s", "lock_timeout": "10s", "idle_in_transaction_session_timeout": "1min"} {
					var got string
					if err := runtime.stores.DB.QueryRowContext(ctx, `SHOW `+setting).Scan(&got); err != nil || got != want {
						t.Errorf("%s = %q, %v; want %s", setting, got, err, want)
					}
				}
			})
		}
	})
}
