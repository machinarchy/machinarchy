package hostaccess

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/ssh"
)

// A session ended by a failed keepalive has no exit status and is a
// connection failure.
func TestSessionWithoutExitStatusIsAConnectionError(t *testing.T) {
	if err := classify(fmt.Errorf("run: %w", &ssh.ExitMissingError{})); !errors.Is(err, ErrConnection) {
		t.Fatalf("classify = %v", err)
	}
}
