// Package sqlitetest gives a test a SQLite database that is already migrated.
// Running every migration takes about a second under the race detector, so it
// is done once per test binary and the file is copied.
//
// A test of the migrations themselves, or of an upgrade, must not use it.
package sqlitetest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/store"
)

var template = sync.OnceValues(migrate)

// Seed creates a migrated database at path, for store.Open to use. A file that
// is already there is left as it is, so a test may reopen its database.
func Seed(t testing.TB, path string) {
	t.Helper()
	content, err := template()
	if err != nil {
		t.Fatalf("migrate the template database: %v", err)
	}
	// #nosec G304 -- a test names its own database.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return
	}
	if err != nil {
		t.Fatalf("create the test database: %v", err)
	}
	_, err = file.Write(content)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatalf("write the test database: %v", err)
	}
}

// migrate returns the file of a new, migrated and empty database.
func migrate() (content []byte, err error) {
	dir, err := os.MkdirTemp("", "machinarchy-sqlitetest-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "template.db")
	// #nosec G101 -- test key material; the template holds no data.
	// Test setup shared by all tests; go test -timeout bounds it.
	stores, err := store.Open(context.Background(), store.Config{Engine: store.EngineSQLite, SQLitePath: path,
		EncryptionSecret: "sqlite-template-key-material-long-enough", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, err
	}
	if err := stores.Close(); err != nil {
		return nil, err
	}
	// Closing the last connection moves the write-ahead log into the file. A
	// log left behind would mean the file alone is not the whole database.
	if info, statErr := os.Stat(path + "-wal"); statErr == nil && info.Size() > 0 {
		return nil, fmt.Errorf("the template database kept a write-ahead log of %d bytes", info.Size())
	}
	// #nosec G304 -- the path was made above.
	return os.ReadFile(path)
}
