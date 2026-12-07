package core

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// RecordRootExecutor stores what the outcome of a privileged task told about
// the target Host's root executor service: code is "" for success. It does
// nothing when the code tells nothing or the store keeps no such records.
func (s *Sink) RecordRootExecutor(ctx context.Context, workspaceID int, target resource.OperationTargetSpec, code, version string) (bool, error) {
	records, ok := s.Operations.(resource.HostRootExecutorRepository)
	state, known := resource.RootExecutorStateOf(code)
	if !ok || !known {
		return false, nil
	}
	return records.SaveHostRootExecutor(ctx, resource.HostRootExecutor{WorkspaceID: workspaceID, HostID: target.HostID,
		HostGeneration: target.HostGeneration, State: state, Version: version, CheckedAt: time.Now().UTC()})
}
