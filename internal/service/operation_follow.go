package service

import (
	"context"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	// followInterval is how old a read may be that followers share. It is a
	// little less than the second after which each of them asks again.
	followInterval = 900 * time.Millisecond
	// followLinger is how long the last read of a run is kept that nobody asks
	// for: a stream that ended comes back after a second.
	followLinger = 10 * time.Second
	// maxFollowedRuns bounds the runs kept at once, and with them the output
	// held in memory. Runs beyond it are read in full each time.
	maxFollowedRuns = 50
)

// FollowedOperation is what one follower may see of a run at the moment.
type FollowedOperation struct {
	Operation *resource.Operation
	// Versions says for each target whether it or its output changed.
	Versions []string
	// ShowsOutput says that the follower may read the output. Without it the
	// Operation holds none.
	ShowsOutput bool
}

// followedRuns keeps the last read of the runs that are followed, so that all
// followers of one run cost one read a second, and only of what changed.
type followedRuns struct {
	mu   sync.Mutex
	runs map[resource.OperationKey]*followedRun
}

type followedRun struct {
	// turn is held while the run is read; it guards view and read.
	turn chan struct{}
	view *resource.OperationView
	read time.Time
	// used and forget are guarded by followedRuns.mu.
	used   time.Time
	forget *time.Timer
}

// FollowOperation is GetOperation for a caller who asks every second. The
// caller's rights are checked on every call, never taken from an earlier one.
func (s *OperationService) FollowOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*FollowedOperation, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	view, err := s.followed.read(ctx, s.operations, resource.OperationKey{WorkspaceID: principal.WorkspaceID, ID: id})
	if err != nil {
		return nil, err
	}
	shown, output, err := s.shownOperation(ctx, principal, view.Operation)
	if err != nil {
		return nil, err
	}
	return &FollowedOperation{Operation: shown, Versions: view.Versions, ShowsOutput: output}, nil
}

func (f *followedRuns) read(ctx context.Context, store resource.OperationViewReader, key resource.OperationKey) (*resource.OperationView, error) {
	run := f.run(key)
	select {
	case run.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-run.turn }()
	if run.view != nil && time.Since(run.read) < followInterval {
		return run.view, nil
	}
	started := time.Now()
	view, err := store.RefreshOperation(ctx, key.WorkspaceID, key.ID, run.view)
	if err != nil {
		return nil, err // only this caller's; the next one reads again
	}
	run.view, run.read = view, started
	return view, nil
}

func (f *followedRuns) run(key resource.OperationKey) *followedRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	run := f.runs[key]
	if run == nil {
		if f.runs == nil {
			f.runs = map[resource.OperationKey]*followedRun{}
		}
		if len(f.runs) >= maxFollowedRuns {
			f.dropOldest()
		}
		run = &followedRun{turn: make(chan struct{}, 1)}
		run.forget = time.AfterFunc(followLinger, func() { f.drop(key, run) })
		f.runs[key] = run
	}
	run.used = now
	run.forget.Reset(followLinger)
	return run
}

func (f *followedRuns) drop(key resource.OperationKey, run *followedRun) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runs[key] == run {
		delete(f.runs, key)
	}
}

// dropOldest makes room; whoever still follows that run reads it anew.
func (f *followedRuns) dropOldest() {
	var oldest resource.OperationKey
	var used time.Time
	for key, run := range f.runs {
		if used.IsZero() || run.used.Before(used) {
			oldest, used = key, run.used
		}
	}
	f.runs[oldest].forget.Stop()
	delete(f.runs, oldest)
}
