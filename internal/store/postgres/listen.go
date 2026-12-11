package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const listenRetry = 2 * time.Second

// Listen calls handle with the payload of every notification on channel until
// ctx ends. It uses a connection of its own, outside any pool, and reconnects
// when it drops. Notifications sent meanwhile are lost, so callers must also
// poll; a transaction-pooling proxy delivers none.
func Listen(ctx context.Context, dsn, channel string, handle func(payload string), logger *slog.Logger) {
	for ctx.Err() == nil {
		if err := listen(ctx, strings.TrimSpace(dsn), channel, handle); err != nil && ctx.Err() == nil {
			logger.Warn("database notification listener failed", "channel", channel, "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(listenRetry):
		}
	}
}

func listen(ctx context.Context, dsn, channel string, handle func(string)) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { //nolint:contextcheck // closes after ctx is cancelled
		closeCtx, cancel := context.WithTimeout(context.Background(), listenRetry)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		handle(notification.Payload)
	}
}
