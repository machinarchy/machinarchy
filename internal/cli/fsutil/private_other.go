//go:build !windows

package fsutil

import (
	"fmt"
	"os"
)

func createTemp(directory string) (*os.File, error) {
	return os.CreateTemp(directory, ".machinarchy-*")
}

// CreatePrivate creates a new file that only its owner can read. It fails when
// path exists.
func CreatePrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the caller's path
}

// CheckPrivate reports whether other users can read or change an open file.
func CheckPrivate(file *os.File) (Exposure, error) {
	info, err := file.Stat()
	if err != nil {
		return Exposure{}, err
	}
	if info.Mode().Perm()&0o077 == 0 {
		return Exposure{}, nil
	}

	return Exposure{How: fmt.Sprintf("mode %04o", info.Mode().Perm()), Fix: "chmod 600 " + file.Name()}, nil
}

// heldOpen: a rename does not care who holds the target.
func heldOpen(error) bool { return false }
