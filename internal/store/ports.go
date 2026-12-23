package store

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// OperationBackend is everything the processes need from Operation
// persistence.
type OperationBackend interface {
	resource.ApplicationOperationStore
	resource.DispatchStore
	resource.OperationTargetReader
	resource.OutputExpirer
	resource.HostFactsHistoryRepository
	resource.FactsRefreshRepository
	resource.HostPackagesRepository
	resource.AgentDeliveryRepository
	resource.BacklogReader
	// RewrapOperationData moves Operation data off an old key (AUDIT S-07).
	RewrapOperationData(ctx context.Context, oldKeyID string, batchSize int) (rewrapped int, remaining int64, err error)
}

// ProfileBackend is Access Profile persistence with the check secret
// retirement needs.
type ProfileBackend interface {
	resource.AccessProfileRepository
	secrets.PinChecker
}

var (
	_ resource.HostStore = (*resources.Store)(nil)
	_ OperationBackend   = (*resources.Store)(nil)
	_ ProfileBackend     = (*resources.Store)(nil)
)
