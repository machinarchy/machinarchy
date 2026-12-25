package telemetry

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// SQLite runs on one connection: what a panic leaves open would block every
// other request for good.
func TestCatchGivesBackTheConnectionAPanicLeftOpen(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	panics := NewJobPanics(nil, slog.New(slog.DiscardHandler), "test")
	for name, leave := range map[string]func(context.Context) error{
		"rows": func(ctx context.Context) error {
			_, err := db.QueryContext(ctx, "SELECT 1 UNION SELECT 2") //nolint:rowserrcheck,sqlclosecheck // left open on purpose
			return err
		},
		"transaction": func(ctx context.Context) error { _, err := db.BeginTx(ctx, nil); return err },
	} {
		err := panics.Catch(context.Background(), func(ctx context.Context) error {
			if err := leave(ctx); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			panic("boom")
		})
		if !errors.Is(err, ErrPanicked) {
			t.Fatalf("%s: Catch = %v, want ErrPanicked", name, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := db.PingContext(ctx); err != nil {
			t.Fatalf("%s: the connection was not given back: %v", name, err)
		}
		cancel()
	}
}

func TestCatchLogsRuntimeErrorsAndNoOtherValue(t *testing.T) {
	var log bytes.Buffer
	panics := NewJobPanics(nil, slog.New(slog.NewTextHandler(&log, nil)), "test")
	_ = panics.Catch(context.Background(), func(context.Context) error { panic(errors.New("password=hunter2")) })
	_ = panics.Catch(context.Background(), func(context.Context) error {
		return errors.New([]string{}[len(log.String())-log.Len()])
	})
	if text := log.String(); strings.Contains(text, "hunter2") || !strings.Contains(text, "*errors.errorString") ||
		!strings.Contains(text, "index out of range") {
		t.Errorf("log = %s", text)
	}
	failed := errors.New("failed")
	if err := panics.Catch(context.Background(), func(context.Context) error { return failed }); !errors.Is(err, failed) {
		t.Errorf("Catch = %v, want the error of the pass", err)
	}
}
