package resource

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// ExecutorState is what the controller last found about the executor on an
// SSH Host (ADR-075 §2, §6).
type ExecutorState string

const (
	ExecutorInstalled           ExecutorState = "installed"
	ExecutorPlatformUnsupported ExecutorState = "platform_unsupported"
	ExecutorCannotRun           ExecutorState = "cannot_run"
	ExecutorNoExec              ExecutorState = "noexec"
	ExecutorDirectoryUnusable   ExecutorState = "directory_unusable"
	ExecutorToolMissing         ExecutorState = "tool_missing"
	ExecutorProtocolUnsupported ExecutorState = "protocol_unsupported"
)

// HostExecutor records the executor of one Host at one generation.
type HostExecutor struct {
	WorkspaceID    domain.WorkspaceID
	HostID         ID
	HostGeneration uint64
	State          ExecutorState
	// Version and Protocol are set when the executor ran.
	Version   string
	Protocol  int
	CheckedAt time.Time
}

// ErrHostExecutorNotFound means nothing is recorded for the Host.
var ErrHostExecutorNotFound = errors.New("host executor not recorded")

// HostExecutorRepository stores the executor state of Hosts.
type HostExecutorRepository interface {
	// SaveHostExecutor replaces the record and reports whether its state,
	// version or generation changed. A Host that is gone is ignored.
	SaveHostExecutor(ctx context.Context, record HostExecutor) (bool, error)
	// GetHostExecutor returns ErrHostExecutorNotFound when none is stored.
	GetHostExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (*HostExecutor, error)
}

// Validate checks a record before it is stored.
func (e HostExecutor) Validate() error {
	if e.WorkspaceID <= 0 || e.HostID.Validate() != nil || e.HostGeneration == 0 || e.CheckedAt.IsZero() || len(e.Version) > 32 {
		return fmt.Errorf("%w: invalid Host executor record", ErrInvalidResource)
	}
	switch e.State {
	case ExecutorInstalled, ExecutorPlatformUnsupported, ExecutorCannotRun, ExecutorNoExec, ExecutorDirectoryUnusable,
		ExecutorToolMissing, ExecutorProtocolUnsupported:
		return nil
	}
	return fmt.Errorf("%w: unknown executor state %q", ErrInvalidResource, e.State)
}
