package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Executor runs tasks on SSH Hosts through the uploaded executor (ADR-075);
// the executor package implements it.
type Executor interface {
	// Ensure puts the verified build on the Host.
	Ensure(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (changed bool, err error)
	// Exec sends one signed request to it.
	Exec(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string, request agentv1.ExecRequest) (agentv1.ExecReply, error)
	// ExecSecrets is Exec with the secret values a privileged task binds.
	ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string, request agentv1.ExecRequest,
		secrets []byte) (agentv1.ExecReply, error)
}

// outputMasker is the part of the SSH connector that masks what a Host
// returns (ADR-072 §2).
type outputMasker interface {
	OutputMasker(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (*resource.OutputMasker, error)
}

// masker returns the masker for output read from host. Wipe it after use.
func (a *Adapter) masker(ctx context.Context, host *resource.Host, revision *resource.AccessProfileRevision, operationID resource.ID) (*resource.OutputMasker, error) {
	// Optional: a connector without it holds no credential to mask, so only the
	// built-in patterns apply.
	if connector, ok := a.deps.Connector.(outputMasker); ok {
		return connector.OutputMasker(ctx, host, revision, string(operationID))
	}
	return resource.NewOutputMasker(nil), nil
}

// maskerWhenAnswered is masker for a target that has not started: it asks again
// while the database does not answer.
func (a *Adapter) maskerWhenAnswered(ctx context.Context, key resource.OperationKey, op *resource.Operation, host *resource.Host,
	revision *resource.AccessProfileRevision) (masker *resource.OutputMasker, err error) {
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() (err error) {
		masker, err = a.masker(ctx, host, revision, op.ID)
		return err
	})
	return masker, err
}

var errNoExecutor = errors.New("no executor builds are configured")

// ensureExecutor runs before every task start (ADR-075 §2): a task never
// starts on a Host without the verified build. A cancelled run stops the
// upload.
func (a *Adapter) ensureExecutor(ctx context.Context, key resource.OperationKey, host *resource.Host, revision *resource.AccessProfileRevision) error {
	if a.deps.Executor == nil {
		return errNoExecutor
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(ctx, key, cancel)
	changed, err := a.deps.Executor.Ensure(ctx, host, revision, string(key.ID))
	if err != nil {
		a.sink.Logger.Warn("executor is not ready on the host", "operation_id", key.ID, "host_id", host.Metadata.ID, "error", err)
	}
	if changed && a.deps.HostRechecker != nil {
		// The Host's Executor condition follows the record.
		if err := a.deps.HostRechecker.RequestHostRecheck(context.WithoutCancel(ctx), key.WorkspaceID, host.Metadata.ID, "executor-changed"); err != nil {
			a.sink.Logger.Warn("queue Host recheck after an executor change failed", "host_id", host.Metadata.ID, "error", err)
		}
	}
	return err
}

// executorErrorClass names a failure of the executor itself, "" when err is
// something else (usually the connection).
func executorErrorClass(err error) resource.ErrorClass {
	switch {
	case errors.Is(err, errNoExecutor):
		return resource.ErrorClassExecutorUnavailable
	case errors.Is(err, resource.ErrExecutorChecksumMismatch):
		return resource.ErrorClassExecutorChecksumMismatch
	case errors.Is(err, resource.ErrExecutorUnsupported):
		return resource.ErrorClassExecutorUnsupported
	case errors.Is(err, resource.ErrExecutorInstall):
		return resource.ErrorClassExecutorInstallFailed
	}
	return ""
}

// refusalClass is the error class of a request the executor refused: nothing
// was started.
func refusalClass(refusal *agentv1.ExecRefusal) resource.ErrorClass {
	return resource.ErrorClass("executor_" + refusal.Code)
}

// execInput is the input of an exec.run task.
func execInput(argv []string) (json.RawMessage, error) {
	if err := domain.ValidateArgv(argv); err != nil {
		return nil, err
	}
	return json.Marshal(agentv1.ExecRunInput{Argv: argv})
}

// withheldNotice replaces output that cannot be masked.
const withheldNotice = "[output not stored: the credential is too long to mask]"

// attachedOutput masks one stream of an attached run. A stream the executor
// cut loses the bytes around the cut that could be part of a match
// (ADR-072 §2).
func attachedOutput(m *resource.OutputMasker, stream *agentv1.ExecStream) string {
	if stream == nil || stream.Size == 0 {
		return ""
	}
	if m.Withholds() {
		return withheldNotice
	}
	head := append([]byte(nil), stream.Data...)
	m.Mask(head)
	if stream.Dropped == 0 && len(stream.Tail) == 0 {
		return string(head)
	}
	tail := append([]byte(nil), stream.Tail...)
	m.Mask(tail)
	head = head[:max(len(head)-m.Edge(), 0)]
	tail = tail[min(m.Edge(), len(tail)):]
	var out strings.Builder
	out.Write(head)
	_, _ = fmt.Fprintf(&out, "\n[%d bytes omitted]\n", stream.Size-int64(len(head))-int64(len(tail)))
	out.Write(tail)
	return out.String()
}

// connectionErrorClass names a failure to reach the Host.
func connectionErrorClass(err error) resource.ErrorClass {
	switch {
	case errors.Is(err, resource.ErrSSHHostKey):
		return resource.ErrorClassHostKeyRejected
	case errors.Is(err, resource.ErrSSHAuth):
		return resource.ErrorClassAuthenticationFailed
	case errors.Is(err, resource.ErrSSHRefused):
		return resource.ErrorClassConnectionRefused
	case errors.Is(err, resource.ErrSSHTimeout):
		return resource.ErrorClassConnectionTimedOut
	case errors.Is(err, resource.ErrSSHNameNotResolved):
		return resource.ErrorClassHostNameNotResolved
	case errors.Is(err, resource.ErrHostAccessUnavailable):
		return resource.ErrorClassAccessProfileUnavailable
	case errors.Is(err, resource.ErrHostAccessCapacity):
		return resource.ErrorClassConnectorAtCapacity
	case errors.Is(err, domain.ErrTargetNotAllowed):
		return resource.ErrorClassTargetNotAllowed
	}
	return resource.ErrorClassConnectionFailed
}
