package hostaccess

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A session ended by a failed keepalive has no exit status and is a
// connection failure.
func TestSessionWithoutExitStatusIsAConnectionError(t *testing.T) {
	if err := classify(fmt.Errorf("run: %w", &ssh.ExitMissingError{})); !errors.Is(err, ErrConnection) {
		t.Fatalf("classify = %v", err)
	}
}

// A timeout, a DNS failure and a closed port give three different reasons.
func TestConnectionFailuresGetTheirOwnReason(t *testing.T) {
	cases := []struct {
		err    error
		reason string
	}{
		{domain.ErrConnectionTimeout, "ConnectionTimedOut"},
		{domain.ErrNameNotResolved, "HostNameNotResolved"},
		{domain.ErrConnectionRefused, "ConnectionRefused"},
		{errors.New("other"), "ConnectionFailed"},
	}
	for _, tc := range cases {
		if got := failureReason(classify(fmt.Errorf("dial: %w", tc.err))); got != tc.reason {
			t.Errorf("%v: reason = %q, want %q", tc.err, got, tc.reason)
		}
	}
}
