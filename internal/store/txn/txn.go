// Package txn runs the write transactions of the stores. It keeps them out of
// each other's way: audit events are written last, and a transaction that the
// database ended because of a deadlock is run again.
package txn

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// maxTries is how often a transaction runs before its deadlock is reported.
const maxTries = 4

// retryPause is the longest pause before the second try; it doubles for each
// further one.
const retryPause = 25 * time.Millisecond

// AuditAppender writes an audit event inside a transaction.
type AuditAppender func(context.Context, *sql.Tx, domain.AuditEvent) error

// CleanUpLimit is the longest statement of a clean-up job, instead of the limit
// that requests have. On a large database one of its statements can take longer
// than a request may, and it would then fail at the same place each time. It
// stays below the two minutes of the leases that these jobs hold.
const CleanUpLimit = 90 * time.Second

type cleanUpKey struct{}

// CleanUp returns a context whose transactions, when started by Run, have the
// limit of a clean-up job. SQLite has no statement limit, so nothing changes.
func CleanUp(ctx context.Context, dialect sqldialect.Dialect) context.Context {
	if dialect != sqldialect.PostgreSQL {
		return ctx
	}
	return context.WithValue(ctx, cleanUpKey{}, true)
}

type queueKey struct{}

// queue holds the audit events of one try of a transaction.
type queue struct {
	db     *sql.DB
	tx     *sql.Tx
	events []queuedEvent
}

type queuedEvent struct {
	workspaceID domain.WorkspaceID
	write       func() error
}

// AuditLast returns an appender that keeps the events of a transaction started
// by Run until everything else in it is written. An audit event locks the
// workspace's chain until commit, so whoever waits for a row after its first
// event can deadlock with the holder of that row, which waits for the chain. In
// any other transaction the event is written at once.
func AuditLast(appendAudit AuditAppender) AuditAppender {
	return func(ctx context.Context, tx *sql.Tx, event domain.AuditEvent) error {
		q, ok := ctx.Value(queueKey{}).(*queue)
		if !ok || q.tx != tx {
			return appendAudit(ctx, tx, event)
		}
		event.Details = maps.Clone(event.Details)
		if name, number := domain.AuditImport(ctx); name != "" {
			if event.Details == nil {
				event.Details = map[string]string{}
			}
			event.Details["import"], event.Details["import_number"] = name, strconv.FormatUint(number, 10)
		}
		// The context names the event's actor, which can differ per event.
		q.events = append(q.events, queuedEvent{event.WorkspaceID, func() error { return appendAudit(ctx, tx, event) }})
		return nil
	}
}

// flush writes the events in the order they were recorded, one workspace after
// the other, so that two transactions lock two chains in the same order.
func (q *queue) flush() error {
	slices.SortStableFunc(q.events, func(a, b queuedEvent) int { return int(a.workspaceID - b.workspaceID) })
	for _, event := range q.events {
		if err := event.write(); err != nil {
			return err
		}
	}
	return nil
}

// Run runs write in one transaction and commits it. write must use the context
// it is given, and can run more than once: after a deadlock PostgreSQL has
// undone the whole transaction, so it runs again from the start, a few times at
// most. Then Run returns domain.ErrBusy.
//
// Inside the write of another Run on the same database it joins that one: its
// rows and events are committed or undone with the rest, and only the outer Run
// tries again. The outer write must then return the error of the inner one,
// because what the inner one wrote before it is still there.
func Run(ctx context.Context, db *sql.DB, logger *slog.Logger, what string, write func(context.Context, *sql.Tx) error) error {
	if q, ok := ctx.Value(queueKey{}).(*queue); ok && q.db == db {
		return write(ctx, q.tx)
	}
	for try := 1; ; try++ {
		err := once(ctx, db, logger, what, write)
		// Only a deadlock is certain to have written nothing. A lost connection
		// during a commit is not, so nothing else is run again.
		if err == nil || !sqldialect.IsDeadlock(err) {
			return err
		}
		if try == maxTries {
			logger.Error("gave up after repeated deadlocks", "operation", what, "tries", try, "error", err)
			return fmt.Errorf("%s: %w: %w", what, domain.ErrBusy, err)
		}
		logger.Warn("transaction ended by a deadlock; trying again", "operation", what, "try", try, "error", err)
		longest := retryPause << (try - 1)
		// #nosec G404 -- spreads the retries; nothing depends on it being secret.
		pause := time.NewTimer(longest/2 + rand.N(longest/2))
		select {
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return fmt.Errorf("%s: %w", what, ctx.Err())
		}
	}
}

// Value is Run for a write that returns a value.
func Value[T any](ctx context.Context, db *sql.DB, logger *slog.Logger, what string, write func(context.Context, *sql.Tx) (T, error)) (T, error) {
	var value T
	err := Run(ctx, db, logger, what, func(ctx context.Context, tx *sql.Tx) (err error) {
		value, err = write(ctx, tx)
		return err
	})
	if err != nil {
		var none T
		return none, err
	}
	return value, nil
}

// Delete runs one statement of a clean-up job in a transaction of its own and
// returns how many rows it changed.
func Delete(ctx context.Context, db *sql.DB, dialect sqldialect.Dialect, logger *slog.Logger, what, query string, args ...any) (int64, error) {
	return Value(CleanUp(ctx, dialect), db, logger, what, func(ctx context.Context, tx *sql.Tx) (int64, error) {
		result, err := tx.ExecContext(ctx, dialect.Bind(query), args...)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", what, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("count rows of %s: %w", what, err)
		}
		return n, nil
	})
}

func once(ctx context.Context, db *sql.DB, logger *slog.Logger, what string, write func(context.Context, *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s: %w", what, err)
	}
	defer sqldialect.Rollback(tx, logger, what)
	if ctx.Value(cleanUpKey{}) != nil {
		// Until the end of this transaction only.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", CleanUpLimit.Milliseconds())); err != nil {
			return fmt.Errorf("set the time limit of %s: %w", what, err)
		}
	}
	events := &queue{db: db, tx: tx}
	if err := write(context.WithValue(ctx, queueKey{}, events), tx); err != nil {
		return err
	}
	if err := events.flush(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s: %w", what, err)
	}
	return nil
}

// Queryer reads one row or many, in a transaction or outside one.
type Queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Reader is the transaction that ctx is part of, or else db. A read over db
// inside a transaction waits forever on SQLite, which has one connection.
func Reader(ctx context.Context, db *sql.DB) Queryer {
	if q, ok := ctx.Value(queueKey{}).(*queue); ok && q.db == db {
		return q.tx
	}
	return db
}
