package ssh

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Every error of reaching a host, through every switch that reads it. Only one
// that cannot have carried the request may be named after a launch or a
// privileged call; anything else leaves the outcome unknown.
func TestConnectionFailureClasses(t *testing.T) {
	cases := []struct {
		name    string // in internal/domain/resource/host_access.go
		err     error
		class   resource.ErrorClass // a run that failed before the launch, facts, a privileged task
		notSent bool                // also when the call itself failed
		launch  resource.ErrorClass // a detached launch; "" means that it may have started
		retried bool                // by a run marked with --retry
		recheck string
	}{
		{"ErrHostAccessUnavailable", resource.ErrHostAccessUnavailable, resource.ErrorClassAccessProfileUnavailable, true,
			resource.ErrorClassLaunchAccessUnavailable, false, ""},
		{"ErrHostAccessCapacity", resource.ErrHostAccessCapacity, resource.ErrorClassConnectorAtCapacity, true,
			resource.ErrorClassLaunchConnectorAtCapacity, true, ""},
		{"ErrSSHConnection", resource.ErrSSHConnection, resource.ErrorClassConnectionFailed, false, "", true, "connection-failed"},
		{"ErrSSHHostKey", resource.ErrSSHHostKey, resource.ErrorClassHostKeyRejected, true,
			resource.ErrorClassLaunchHostKeyRejected, false, "host-key-rejected"},
		{"ErrSSHAuth", resource.ErrSSHAuth, resource.ErrorClassAuthenticationFailed, true,
			resource.ErrorClassLaunchAuthenticationFailed, false, "connection-failed"},
		{"ErrSSHTimeout", resource.ErrSSHTimeout, resource.ErrorClassConnectionTimedOut, false, "", true, "connection-failed"},
		{"ErrSSHRefused", resource.ErrSSHRefused, resource.ErrorClassConnectionRefused, true,
			resource.ErrorClassLaunchConnectionRefused, true, "connection-failed"},
		{"ErrSSHNameNotResolved", resource.ErrSSHNameNotResolved, resource.ErrorClassHostNameNotResolved, true,
			resource.ErrorClassHostNameNotResolved, true, "connection-failed"},
		{"", domain.ErrTargetNotAllowed, resource.ErrorClassTargetNotAllowed, true, resource.ErrorClassLaunchTargetNotAllowed, false, ""},
		{"", errors.New("connection reset"), resource.ErrorClassConnectionFailed, false, "", false, ""},
	}
	declared := declaredHostAccessErrors(t)
	for _, tc := range cases {
		delete(declared, tc.name)
		wrapped := fmt.Errorf("dial: %w", tc.err)
		if got := connectionErrorClass(wrapped); got != tc.class {
			t.Errorf("%v: class %q, want %q", tc.err, got, tc.class)
		}
		if got := refusedBeforeSending(wrapped); got != tc.notSent {
			t.Errorf("%v: refused before sending = %v, want %v", tc.err, got, tc.notSent)
		}
		if got, definite := notLaunched(wrapped); got != tc.launch || definite != (tc.launch != "") {
			t.Errorf("%v: not launched = %q, %v; want %q", tc.err, got, definite, tc.launch)
		}
		if got := transientFailure(wrapped); got != tc.retried {
			t.Errorf("%v: retried = %v, want %v", tc.err, got, tc.retried)
		}
		if got := recheckReason(wrapped); got != tc.recheck {
			t.Errorf("%v: recheck %q, want %q", tc.err, got, tc.recheck)
		}
	}
	for name := range declared {
		t.Errorf("resource.%s has no case here: decide what each switch says about it", name)
	}
}

// declaredHostAccessErrors reads the names of the errors that reaching a host
// can fail with.
func declaredHostAccessErrors(t *testing.T) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../../domain/resource/host_access.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		if value, ok := node.(*ast.ValueSpec); ok {
			for _, name := range value.Names {
				if strings.HasPrefix(name.Name, "ErrSSH") || strings.HasPrefix(name.Name, "ErrHostAccess") {
					names[name.Name] = true
				}
			}
		}
		return true
	})
	if len(names) == 0 {
		t.Fatal("no errors found in host_access.go")
	}
	return names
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
