package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// slowViews takes a while for each read and counts them.
type slowViews struct {
	mu    sync.Mutex
	reads int
	err   error
}

func (s *slowViews) RefreshOperation(ctx context.Context, _ domain.WorkspaceID, id resource.ID, _ *resource.OperationView) (*resource.OperationView, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(100 * time.Millisecond):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return &resource.OperationView{Operation: &resource.Operation{ID: id}}, s.err
}

func (f *followedRuns) kept() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.runs)
}

func TestFollowersShareOneReadASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, runs := &slowViews{}, &followedRuns{}
		key := resource.OperationKey{WorkspaceID: 1, ID: "run"}
		var wg sync.WaitGroup
		for i := range 5 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * 70 * time.Millisecond)
				for range 10 {
					if _, err := runs.read(t.Context(), store, key); err != nil {
						t.Error(err)
					}
					time.Sleep(time.Second)
				}
			})
		}
		wg.Wait()
		if store.reads > 12 {
			t.Fatalf("5 followers for 10 seconds cost %d reads", store.reads)
		}

		// Who gives up while another reads does not wait, and stops nobody.
		time.Sleep(time.Second)
		wg.Go(func() {
			if _, err := runs.read(t.Context(), store, key); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := runs.read(gone, store, key); !errors.Is(err, context.Canceled) {
			t.Errorf("a follower that left = %v", err)
		}
		wg.Wait()

		// A read that fails is not kept: the run may be deleted.
		time.Sleep(time.Second)
		store.err = resource.ErrOperationNotFound
		for range 2 {
			if _, err := runs.read(t.Context(), store, key); !errors.Is(err, resource.ErrOperationNotFound) {
				t.Fatalf("a deleted run = %v", err)
			}
		}

		time.Sleep(followLinger + time.Second)
		if runs.kept() != 0 {
			t.Fatal("a run nobody follows is still kept")
		}
	})
}

func TestFollowedRunsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, runs := &slowViews{}, &followedRuns{}
		for i := range maxFollowedRuns + 20 {
			if _, err := runs.read(t.Context(), store, resource.OperationKey{WorkspaceID: 1, ID: resource.ID(fmt.Sprint(i))}); err != nil {
				t.Fatal(err)
			}
			if runs.kept() > maxFollowedRuns {
				t.Fatalf("%d runs are kept", runs.kept())
			}
		}
		time.Sleep(followLinger + time.Second)
		if runs.kept() != 0 {
			t.Fatalf("%d runs are still kept", runs.kept())
		}
	})
}
