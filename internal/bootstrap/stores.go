package bootstrap

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

// openStores opens the configured database, migrates it and builds the
// repositories over it.
func openStores(ctx context.Context, cfg bootconfig.Config) (*store.Stores, error) {
	// The root of trust (MACHINARCHY_KMS_PROVIDER=local): the Secret Store and
	// the Operation data store share it, so one rewrap covers both.
	keys, err := secrets.NewLocalProvider(cfg.EncryptionKeyID, cfg.EncryptionSecret, cfg.EncryptionPreviousKeys)
	if err != nil {
		return nil, fmt.Errorf("initialize key provider: %w", err)
	}
	stores, err := store.Open(ctx, store.Config{
		Engine: string(cfg.Database.Engine), SQLitePath: cfg.Database.Path,
		PostgresURL: cfg.Database.URL, MaxOpenConns: cfg.Database.MaxOpenConns,
		MaxIdleConns: cfg.Database.MaxIdleConns, ConnMaxLifetime: cfg.Database.ConnMaxLifetime,
		ConnectTimeout: cfg.Database.ConnectTimeout, MigrationTimeout: cfg.Database.MigrationTimeout, EncryptionSecret: cfg.EncryptionSecret,
		StatementTimeout: cfg.HTTP.StatementTimeout(), LockTimeout: cfg.HTTP.LockTimeout(),
		ConnMaxIdleTime: cfg.Database.ConnMaxIdleTime, IdleTransactionTimeout: bootconfig.DatabaseIdleTransactionTimeout,
		Keys:   keys,
		Logger: slog.Default(),
	})
	if err != nil {
		return nil, fmt.Errorf("open datastore: %w", err)
	}
	return stores, nil
}
