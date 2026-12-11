package core

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// RecordRootExecutor stores what the outcome of a privileged task told about
// the target Host's root executor service: code is "" for success. It does
// nothing when the code tells nothing.
func (s *Sink) RecordRootExecutor(ctx context.Context, workspaceID domain.WorkspaceID, target resource.OperationTargetSpec, code, version string) (bool, error) {
	state, known := resource.RootExecutorStateOf(code)
	if !known {
		return false, nil
	}
	return s.Operations.SaveHostRootExecutor(ctx, resource.HostRootExecutor{WorkspaceID: workspaceID, HostID: target.HostID,
		HostGeneration: target.HostGeneration, State: state, Version: version, CheckedAt: time.Now().UTC()})
}
