package testutil

import (
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
)

// WantPrivate fails the test when another user can read the file at path.
func WantPrivate(t testing.TB, path string) {
	t.Helper()
	file, err := os.Open(path) // #nosec G304 -- a test path
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	exposure, err := fsutil.CheckPrivate(file)
	if err != nil {
		t.Fatal(err)
	}
	if exposure.How != "" {
		t.Fatalf("%s is not private: %s", path, exposure.How)
	}
}
