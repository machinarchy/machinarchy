package store

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLogLinesCarryTheirComponent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	stores, err := Open(context.Background(), Config{
		Engine: EngineSQLite, SQLitePath: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second,
		EncryptionSecret: "store-logger-test-secret-that-is-at-least-32-bytes",
		Logger:           slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Errorf("close stores: %v", err)
		}
	})
	lines := 0
	decoder := json.NewDecoder(&logs)
	for decoder.More() {
		var line map[string]any
		if err := decoder.Decode(&line); err != nil {
			t.Fatal(err)
		}
		lines++
		if line["component"] != "store-migrations" {
			t.Fatalf("log line without its component: %v", line)
		}
	}
	if lines == 0 {
		t.Fatal("opening a new database logged nothing to the given logger")
	}
}
