//go:build !windows

// Package testutil helps tests to check who can read a file, on every system.
package testutil

import (
	"os"
	"testing"
)

// LetOthersRead opens the file at path to every user.
func LetOthersRead(t testing.TB, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o644); err != nil { // #nosec G302 -- what the test is about
		t.Fatal(err)
	}
}
