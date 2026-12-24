package txn

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// deadlock is what the PostgreSQL driver returns for one.
type deadlock struct{}

func (deadlock) Error() string    { return "deadlock detected" }
func (deadlock) SQLState() string { return "40P01" }

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE notes(note TEXT)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func notes(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT note FROM notes ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var found []string
	for rows.Next() {
		var note string
		if err := rows.Scan(&note); err != nil {
			t.Fatal(err)
		}
		found = append(found, note)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

func note(ctx context.Context, tx *sql.Tx, text string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO notes(note) VALUES(?)`, text)
	return err
}

// audit notes an event as "audit WORKSPACE ACTION ACTOR DETAIL".
var audit = AuditLast(func(ctx context.Context, tx *sql.Tx, event domain.AuditEvent) error {
	if event.Action == "refused" {
		return errors.New("refused")
	}
	actor, _ := domain.AuditActorFrom(ctx)
	return note(ctx, tx, fmt.Sprintf("audit %d %s %s %s", event.WorkspaceID, event.Action, actor.Username, event.Details["k"]))
})

func TestAuditEventsComeLast(t *testing.T) {
	db := open(t)
	details := map[string]string{"k": "then"}
	err := Run(context.Background(), db, slog.New(slog.DiscardHandler), "test", func(ctx context.Context, tx *sql.Tx) error {
		if err := audit(domain.WithAuditActor(ctx, domain.AuditActor{Username: "ann"}), tx, domain.AuditEvent{WorkspaceID: 2, Action: "a", Details: details}); err != nil {
			return err
		}
		details["k"] = "later"
		if err := audit(ctx, tx, domain.AuditEvent{WorkspaceID: 1, Action: "b"}); err != nil {
			return err
		}
		if err := audit(ctx, tx, domain.AuditEvent{WorkspaceID: 2, Action: "c"}); err != nil {
			return err
		}
		return note(ctx, tx, "row")
	})
	if err != nil {
		t.Fatal(err)
	}
	// The rows, then one chain after the other, each in its order.
	if got, want := notes(t, db), []string{"row", "audit 1 b  ", "audit 2 a ann then", "audit 2 c  "}; !slices.Equal(got, want) {
		t.Fatalf("written = %q, want %q", got, want)
	}
}

// An event of a transaction that Run did not start is written at once.
func TestAuditOutsideRunIsWrittenAtOnce(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(audit(ctx, tx, domain.AuditEvent{WorkspaceID: 1, Action: "a"}), note(ctx, tx, "row"), tx.Commit()); err != nil {
		t.Fatal(err)
	}
	if got, want := notes(t, db), []string{"audit 1 a  ", "row"}; !slices.Equal(got, want) {
		t.Fatalf("written = %q, want %q", got, want)
	}
}

func TestRefusedAuditEventUndoesTheRows(t *testing.T) {
	db := open(t)
	err := Run(context.Background(), db, slog.New(slog.DiscardHandler), "test", func(ctx context.Context, tx *sql.Tx) error {
		return errors.Join(note(ctx, tx, "row"), audit(ctx, tx, domain.AuditEvent{WorkspaceID: 1, Action: "refused"}))
	})
	if err == nil || err.Error() != "refused" {
		t.Fatalf("Run = %v, want the refusal", err)
	}
	if got := notes(t, db); len(got) != 0 {
		t.Fatalf("written = %q, want nothing", got)
	}
}

func TestDeadlockIsRetried(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct {
		name      string
		deadlocks int
		then      error
		tries     int
		want      error
		written   []string
	}{
		{"none", 0, nil, 1, nil, []string{"row", "audit 1 a  "}},
		{"twice", 2, nil, 3, nil, []string{"row", "audit 1 a  "}},
		{"always", 100, nil, maxTries, domain.ErrBusy, nil},
		{"another error is not retried", 0, other, 1, other, nil},
		{"another error after a deadlock", 1, other, 2, other, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := open(t)
			var log bytes.Buffer
			tries := 0
			value, err := Value(context.Background(), db, slog.New(slog.NewTextHandler(&log, nil)), "test", func(ctx context.Context, tx *sql.Tx) (int, error) {
				tries++
				if err := errors.Join(note(ctx, tx, "row"), audit(ctx, tx, domain.AuditEvent{WorkspaceID: 1, Action: "a"})); err != nil {
					return 0, err
				}
				if tries <= tc.deadlocks {
					return 7, fmt.Errorf("wrapped: %w", deadlock{})
				}
				return tries, tc.then
			})
			if !errors.Is(err, tc.want) || tries != tc.tries {
				t.Fatalf("Value = %v after %d tries, want %v after %d", err, tries, tc.want, tc.tries)
			}
			if tc.want == nil && value != tries || tc.want != nil && value != 0 {
				t.Errorf("value = %d after %v", value, err)
			}
			if got := notes(t, db); !slices.Equal(got, tc.written) {
				t.Errorf("written = %q, want %q", got, tc.written)
			}
			if got, want := strings.Count(log.String(), "trying again"), min(tc.deadlocks, maxTries-1); got != want {
				t.Errorf("logged %d retries, want %d", got, want)
			}
		})
	}
}

func TestCancelledContextEndsTheRetries(t *testing.T) {
	db := open(t)
	ctx, cancel := context.WithCancel(context.Background())
	tries := 0
	err := Run(ctx, db, slog.New(slog.DiscardHandler), "test", func(context.Context, *sql.Tx) error {
		tries++
		cancel()
		return deadlock{}
	})
	if !errors.Is(err, context.Canceled) || tries != 1 {
		t.Fatalf("Run = %v after %d tries, want context.Canceled after 1", err, tries)
	}
}
