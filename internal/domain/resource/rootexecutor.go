package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	agentv1 "github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// RootExecutorState is what the last privileged task found about the root
// executor service of a Host (ADR-075 §4).
type RootExecutorState string

const (
	RootExecutorPresent RootExecutorState = "present"
	RootExecutorMissing RootExecutorState = "missing"
	// RootExecutorDenied: the service is there, but the agent or login user
	// may not use it.
	RootExecutorDenied RootExecutorState = "denied"
)

const maxExecutorVersionLength = 32

// HostRootExecutor records the root executor of one Host at one generation.
type HostRootExecutor struct {
	WorkspaceID    domain.WorkspaceID
	HostID         ID
	HostGeneration uint64
	State          RootExecutorState
	// Version is empty unless a task ran in the service.
	Version   string
	CheckedAt time.Time
}

// ErrHostRootExecutorNotFound means nothing is recorded for the Host.
var ErrHostRootExecutorNotFound = errors.New("host root executor not recorded")

// HostRootExecutorRepository stores the root executor state of Hosts.
type HostRootExecutorRepository interface {
	// SaveHostRootExecutor replaces the record and reports whether its state,
	// version or generation changed. An empty version keeps the known one of
	// the same state and generation. A Host that is gone is ignored.
	SaveHostRootExecutor(ctx context.Context, record HostRootExecutor) (bool, error)
	// GetHostRootExecutor returns ErrHostRootExecutorNotFound when none is
	// stored.
	GetHostRootExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (*HostRootExecutor, error)
}

// Validate checks a record before it is stored.
func (e HostRootExecutor) Validate() error {
	if e.WorkspaceID <= 0 || e.HostID.Validate() != nil || e.HostGeneration == 0 || e.CheckedAt.IsZero() ||
		len(e.Version) > maxExecutorVersionLength {
		return fmt.Errorf("%w: invalid Host root executor record", ErrInvalidResource)
	}
	switch e.State {
	case RootExecutorPresent, RootExecutorMissing, RootExecutorDenied:
		return nil
	}
	return fmt.Errorf("%w: unknown root executor state %q", ErrInvalidResource, e.State)
}

// RootExecutorStateOf says what the code of a privileged task's outcome, ""
// for success, tells about the service. false means it tells nothing.
func RootExecutorStateOf(code string) (RootExecutorState, bool) {
	switch code {
	case "", agentv1.CodeTaskNotAllowed:
		return RootExecutorPresent, true
	case agentv1.CodePrivilegedExecutorMissing:
		return RootExecutorMissing, true
	case agentv1.CodePrivilegedExecutorDenied:
		return RootExecutorDenied, true
	}
	return "", false
}

// RootExecutorVersion is the version an executor.probe output names, "" when
// it names none.
func RootExecutorVersion(output []byte) string {
	var probe agentv1.ExecutorProbe
	if json.Unmarshal(output, &probe) != nil || len(probe.ExecutorVersion) > maxExecutorVersionLength {
		return ""
	}
	return probe.ExecutorVersion
}
