//go:build !windows

package beside_test

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Opening a pipe that nobody writes to waits forever.
func TestDoesNotWaitForAPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		_, problems := collect(t, dir, item("pipe"))
		if len(problems) == 1 {
			done <- problems[0].Message
			return
		}
		done <- ""
	}()
	select {
	case got := <-done:
		if !strings.Contains(got, "is not a normal file") {
			t.Fatalf("got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting for the pipe")
	}
}
