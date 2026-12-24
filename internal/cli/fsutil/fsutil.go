// Package fsutil holds the file routines the CLI uses for files that contain,
// or sit next to, credentials: on every system only the person who runs the
// CLI can read what it writes.
package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Exposure says how a file is open to other users, and the commands that make
// it private. The zero value means that it is private.
type Exposure struct {
	How string
	Fix string
}

// WriteAtomic replaces the file at path with data. The directory is created
// with dirMode if it is missing. The data is written to a temporary file in
// the same directory, private before anything is written to it, synced, and
// renamed over the target, so a crash or a second process never leaves a
// half-written or world-readable file behind. On Windows the modes do not
// apply: the file is always private.
func WriteAtomic(path string, data []byte, dirMode, fileMode fs.FileMode) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, dirMode); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	file, err := createTemp(directory)
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tempPath := file.Name()
	defer func() {
		if err := os.Remove(tempPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("failed to remove temporary file", "path", tempPath, "error", err)
		}
	}()

	writeErr := func() (retErr error) {
		defer func() {
			if err := file.Close(); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close temporary file: %w", err))
			}
		}()

		if err := file.Chmod(fileMode); err != nil {
			return fmt.Errorf("secure temporary file: %w", err)
		}
		if _, err := file.Write(data); err != nil {
			return fmt.Errorf("write file: %w", err)
		}

		return file.Sync()
	}()
	if writeErr != nil {
		return writeErr
	}

	if err := replace(tempPath, path, os.Rename, heldOpen, time.Sleep); err != nil {
		return fmt.Errorf("replace file: %w", err)
	}

	return nil
}

// replaceWaits is how long a rename waits for a program that holds the target,
// such as a virus scanner or another machinarchy. Together about two seconds.
var replaceWaits = []time.Duration{
	20 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second,
}

// replace renames from over to. It tries again while busy says that another
// program holds the target. The old file stays as it is when it gives up.
func replace(from, to string, rename func(from, to string) error, busy func(error) bool, sleep func(time.Duration)) error {
	err := rename(from, to)
	for _, wait := range replaceWaits {
		if err == nil || !busy(err) {
			return err
		}
		sleep(wait)
		err = rename(from, to)
	}
	if err != nil && busy(err) {
		return fmt.Errorf("another program may hold %s open, or it is write-protected; it was not changed: %w", to, err)
	}

	return err
}

// ArgPath is a path from the command line. PowerShell and cmd pass "~" on as it
// is, so on Windows the CLI replaces it, as a POSIX shell has done already.
func ArgPath(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}

	return ExpandHome(path)
}

// ExpandHome replaces a "~" at the start of path with the home folder.
func ExpandHome(path string) string {
	rest, found := strings.CutPrefix(path, "~")
	if !found || rest != "" && rest[0] != '/' && !os.IsPathSeparator(rest[0]) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}

	return filepath.Join(home, rest)
}
