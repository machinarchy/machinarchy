//go:build unix

package sqlite

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// ErrManagerRunning reports that another control manager holds the database.
var ErrManagerRunning = errors.New("another control manager already uses this SQLite database; run one per SQLite file or use PostgreSQL (ADR-047)")

// LockManager takes the exclusive control-manager lock of an existing SQLite
// database: an advisory lock on "<database>.manager.lock". Closing the result
// releases it, as does the end of the process, so a crash leaves nothing to
// clean up. The lock file itself stays: removing it would let two processes
// lock different files.
func LockManager(databasePath string) (io.Closer, error) {
	absolutePath, err := filepath.Abs(databasePath)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite database path: %w", err)
	}
	// Paths through a symlinked directory must share one lock.
	resolved, err := filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite database path: %w", err)
	}
	// #nosec G304 -- the operator configures the database path.
	file, err := os.OpenFile(resolved+".manager.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open control manager lock file: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		closeErr := file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.Join(ErrManagerRunning, closeErr)
		}
		return nil, errors.Join(fmt.Errorf("lock control manager lock file: %w", err), closeErr)
	}
	return file, nil
}
