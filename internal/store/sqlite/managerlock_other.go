//go:build !unix

package sqlite

import (
	"errors"
	"io"
)

// ErrManagerRunning reports that another control manager holds the database.
var ErrManagerRunning = errors.New("another control manager already uses this SQLite database")

// LockManager refuses to run without a lock: the server is not built for this
// platform.
func LockManager(string) (io.Closer, error) {
	return nil, errors.New("a control manager on SQLite is not supported on this platform")
}
