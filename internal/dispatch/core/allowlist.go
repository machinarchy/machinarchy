package core

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// RecordAllowList keeps the allow list just seen on the target Host, so that
// what is left to do there can be shown (ADR-133 §8). Losing it changes nothing
// on the Host, so a failure is only logged.
func (s *Sink) RecordAllowList(ctx context.Context, workspaceID domain.WorkspaceID, target resource.OperationTargetSpec, service bool, file string) {
	list := resource.NewHostAllowList(workspaceID, target.HostID, target.HostGeneration, service, file, time.Now().UTC())
	if err := s.Operations.SaveHostAllowList(ctx, list); err != nil {
		s.Logger.Warn("keeping the allow list of a Host failed", "host_id", target.HostID, "error", err)
	}
}
