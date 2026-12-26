package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func attachedAttempt(t *testing.T, executor *scriptedExecutor) (resource.TargetState, *resource.TargetResult, bool) {
	t.Helper()
	a := &Adapter{
		deps: Dependencies{Executor: executor},
		sink: &core.Sink{Operations: &factsStore{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: core.NewMetrics(nil)},
	}
	op := &resource.Operation{ID: "operation-1", WorkspaceID: 1, Spec: resource.OperationSpec{
		Task: resource.ExecTask([]string{"uptime"}, false, 10)}}
	host := &resource.Host{Metadata: resource.HostMetadata{ID: "host-1", WorkspaceID: 1}}
	return a.runAttempt(context.Background(), resource.OperationKey{WorkspaceID: 1, ID: op.ID}, op,
		resource.OperationTargetSpec{HostID: "host-1"}, host, &resource.AccessProfileRevision{}, 1)
}

// A run that could not connect says why. After the launch call went out the
// program may have run, so only a refusal that cannot have carried it is named.
func TestAttachedConnectionFailureClasses(t *testing.T) {
	for name, tc := range map[string]struct {
		executor  scriptedExecutor
		class     resource.ErrorClass
		retryable bool
	}{
		"key refused before launch":    {scriptedExecutor{ensureErr: resource.ErrSSHAuth}, resource.ErrorClassAuthenticationFailed, false},
		"closed port before launch":    {scriptedExecutor{ensureErr: resource.ErrSSHRefused}, resource.ErrorClassConnectionRefused, true},
		"host key before launch":       {scriptedExecutor{ensureErr: resource.ErrSSHHostKey}, resource.ErrorClassHostKeyRejected, false},
		"denied address before launch": {scriptedExecutor{ensureErr: domain.ErrTargetNotAllowed}, resource.ErrorClassTargetNotAllowed, false},
		"timeout before launch":        {scriptedExecutor{ensureErr: resource.ErrSSHTimeout}, resource.ErrorClassConnectionTimedOut, true},
		"unknown name before launch":   {scriptedExecutor{ensureErr: resource.ErrSSHNameNotResolved}, resource.ErrorClassHostNameNotResolved, true},
		"unknown name at launch":       {scriptedExecutor{execErr: resource.ErrSSHNameNotResolved}, resource.ErrorClassHostNameNotResolved, true},
		"other error before launch":    {scriptedExecutor{ensureErr: errors.New("reset")}, resource.ErrorClassConnectionFailed, false},
		"key refused at launch":        {scriptedExecutor{execErr: resource.ErrSSHAuth}, resource.ErrorClassAuthenticationFailed, false},
		"closed port at launch":        {scriptedExecutor{execErr: resource.ErrSSHRefused}, resource.ErrorClassConnectionRefused, true},
		"timeout at launch":            {scriptedExecutor{execErr: resource.ErrSSHTimeout}, resource.ErrorClassRemoteExecutionFailed, true},
		"session lost at launch":       {scriptedExecutor{execErr: errors.New("connection reset")}, resource.ErrorClassRemoteExecutionFailed, false},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.executor.ensureErr != nil {
				tc.executor.ensureErr = fmt.Errorf("dial: %w", tc.executor.ensureErr)
			}
			if tc.executor.execErr != nil {
				tc.executor.execErr = fmt.Errorf("dial: %w", tc.executor.execErr)
			}
			state, result, retryable := attachedAttempt(t, &tc.executor)
			if state != resource.TargetFailed || result == nil || result.ErrorClass != tc.class || retryable != tc.retryable {
				t.Fatalf("state = %q, result = %+v, retryable = %v; want class %q, retryable %v", state, result, retryable, tc.class, tc.retryable)
			}
		})
	}
}
