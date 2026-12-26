package ssh

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (e *scriptedExecutor) ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest, _ []byte) (agentv1.ExecReply, error) {
	return e.Exec(ctx, host, profile, operationID, request)
}

// Once a privileged request may have reached the Host, only an answer settles
// it: anything else is an unknown outcome, never a failure that invites a
// second run.
func TestPrivilegedOutcomes(t *testing.T) {
	one := 1
	for name, tc := range map[string]struct {
		executor scriptedExecutor
		state    resource.TargetState
		class    resource.ErrorClass
		sent     bool
	}{
		"not installed": {executor: scriptedExecutor{ensureErr: resource.ErrExecutorInstall},
			state: resource.TargetFailed, class: resource.ErrorClassExecutorInstallFailed},
		"refused connection": {executor: scriptedExecutor{execErr: resource.ErrSSHRefused},
			state: resource.TargetFailed, class: resource.ErrorClassConnectionRefused, sent: true},
		"unknown name": {executor: scriptedExecutor{execErr: resource.ErrSSHNameNotResolved},
			state: resource.TargetFailed, class: resource.ErrorClassHostNameNotResolved, sent: true},
		"no reply": {executor: scriptedExecutor{execErr: resource.ErrExecutorNoReply},
			state: resource.TargetInterrupted, class: resource.ErrorClassOutcomeUnknown, sent: true},
		"broken connection": {executor: scriptedExecutor{execErr: errors.New("connection reset")},
			state: resource.TargetInterrupted, class: resource.ErrorClassOutcomeUnknown, sent: true},
		"still running": {executor: scriptedExecutor{reply: agentv1.ExecReply{}},
			state: resource.TargetInterrupted, class: resource.ErrorClassOutcomeUnknown, sent: true},
		"timed out": {executor: scriptedExecutor{reply: agentv1.ExecReply{TimedOut: true}},
			state: resource.TargetTimedOut, class: resource.ErrorClassTimeout, sent: true},
		"non-zero exit": {executor: scriptedExecutor{reply: agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &one}},
			state: resource.TargetFailed, class: resource.ErrorClassExecutionFailed, sent: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := &Adapter{
				deps: Dependencies{Executor: &tc.executor, Connector: maskingConnector{credential: "ssh-test-password"}},
				sink: &core.Sink{Operations: &factsStore{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
			}
			op := &resource.Operation{ID: "operation-1", WorkspaceID: 1, Spec: resource.OperationSpec{
				Task: resource.TaskSpec{Name: agentv1.TaskExecutorProbe, TimeoutSeconds: 10}}}
			host := &resource.Host{Metadata: resource.HostMetadata{ID: "host-1", WorkspaceID: 1}}
			state, result, sent := a.runPrivilegedTarget(context.Background(), resource.OperationKey{WorkspaceID: 1, ID: op.ID},
				resource.Dispatch{Operation: op}, host, &resource.AccessProfileRevision{})
			if state != tc.state || result == nil || result.ErrorClass != tc.class || sent != tc.sent {
				t.Fatalf("state = %q, result = %+v, sent = %v", state, result, sent)
			}
		})
	}
}
