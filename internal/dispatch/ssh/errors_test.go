package ssh

import (
	"errors"
	"fmt"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Only a failure that cannot have carried the request may end a privileged
// task as Failed; anything else leaves its outcome unknown.
func TestConnectionFailureClasses(t *testing.T) {
	for _, tc := range []struct {
		err     error
		class   resource.ErrorClass
		notSent bool
	}{
		{resource.ErrSSHHostKey, resource.ErrorClassHostKeyRejected, true},
		{resource.ErrSSHAuth, resource.ErrorClassAuthenticationFailed, true},
		{resource.ErrSSHRefused, resource.ErrorClassConnectionRefused, true},
		{resource.ErrHostAccessUnavailable, resource.ErrorClassAccessProfileUnavailable, true},
		{resource.ErrHostAccessCapacity, resource.ErrorClassConnectorAtCapacity, true},
		{domain.ErrTargetNotAllowed, resource.ErrorClassTargetNotAllowed, true},
		{errors.New("connection reset"), resource.ErrorClassConnectionFailed, false},
	} {
		wrapped := fmt.Errorf("dial: %w", tc.err)
		if got := connectionErrorClass(wrapped); got != tc.class {
			t.Errorf("%v: class %q, want %q", tc.err, got, tc.class)
		}
		if got := refusedBeforeSending(wrapped); got != tc.notSent {
			t.Errorf("%v: refused before sending = %v, want %v", tc.err, got, tc.notSent)
		}
	}
}

func TestExecutorFailureClasses(t *testing.T) {
	for err, want := range map[error]resource.ErrorClass{
		errNoExecutor:                        resource.ErrorClassExecutorUnavailable,
		resource.ErrExecutorChecksumMismatch: resource.ErrorClassExecutorChecksumMismatch,
		resource.ErrExecutorUnsupported:      resource.ErrorClassExecutorUnsupported,
		resource.ErrExecutorInstall:          resource.ErrorClassExecutorInstallFailed,
		resource.ErrSSHRefused:               "",
	} {
		if got := executorErrorClass(fmt.Errorf("ensure: %w", err)); got != want {
			t.Errorf("%v: class %q, want %q", err, got, want)
		}
	}
}

func TestNewRequiresDependencies(t *testing.T) {
	if _, err := New(Dependencies{}); err == nil {
		t.Fatal("an adapter without dependencies was built")
	}
}
