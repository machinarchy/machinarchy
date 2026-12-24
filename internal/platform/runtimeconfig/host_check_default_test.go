package runtimeconfig_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
)

const week = 7 * 24 * 60 * 60

func withHostCheck(seconds int) runtimeconfig.Config {
	c := runtimeconfig.Defaults()
	c.Reconciliation.SSHHostCheckSeconds = seconds
	return c
}

// A stored week is replaced only when no revision shows a choice (ADR-114 §3).
func TestTheOldHostCheckDefaultIsReplacedOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		stored   []int // the value in each revision, oldest first; 0 is none
		replaced bool
	}{
		"the seeded week":                       {[]int{week}, true},
		"a week in every revision":              {[]int{week, week, week}, true},
		"stored before the setting existed":     {[]int{0}, true},
		"before the setting, then a week":       {[]int{0, week}, true},
		"another interval":                      {[]int{week, 3600}, false},
		"back to a week after another interval": {[]int{week, 3600, week}, false},
		"a week chosen on a new server":         {[]int{600, week}, false},
		"no value after another interval":       {[]int{week, 3600, 0}, false},
		"the new default":                       {[]int{600}, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := repository(t)
			for i, seconds := range tc.stored {
				var err error
				if i == 0 {
					_, err = repo.Seed(ctx, withHostCheck(seconds))
				} else {
					_, err = repo.Publish(ctx, uint64(i), withHostCheck(seconds), 1, "", 0)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before, err := repo.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}

			service, _ := newService(t, repo)
			if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
				t.Fatal(err)
			}
			after, err := service.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot, _ := service.Snapshot(); snapshot.Revision.Revision != after.Revision {
				t.Fatalf("started with revision %d, stored %d", snapshot.Revision.Revision, after.Revision)
			}
			if !tc.replaced {
				if after.Revision != before.Revision || after.Checksum != before.Checksum {
					t.Fatalf("revision %d became %d", before.Revision, after.Revision)
				}
				return
			}
			if after.Revision != before.Revision+1 || after.CreatedBy != 0 || after.ChangeNote == "" {
				t.Fatalf("published %+v", after)
			}
			if got := after.Config.Reconciliation.SSHHostCheckInterval(); got != 10*time.Minute {
				t.Fatalf("interval = %v", got)
			}
			same := after.Config
			same.Reconciliation.SSHHostCheckSeconds = before.Config.Reconciliation.SSHHostCheckSeconds
			if sum, err := same.Checksum(); err != nil || sum != before.Checksum {
				t.Fatalf("another setting changed: %+v (%v)", after.Config, err)
			}

			// The owner goes back to a week: the next start leaves it.
			if _, err := service.Rollback(ctx, owner, after.Revision, before.Revision, "a week is enough"); err != nil {
				t.Fatal(err)
			}
			restarted, _ := newService(t, repo)
			if err := restarted.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
				t.Fatal(err)
			}
			if snapshot, _ := restarted.Snapshot(); snapshot.Revision.Revision != after.Revision+1 {
				t.Fatalf("the restored revision was replaced: %+v", snapshot.Revision)
			}
		})
	}
}

// More revisions than one page: the choice is in the oldest ones.
func TestAnOldChoiceIsFoundBehindManyRevisions(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	if _, err := repo.Seed(ctx, withHostCheck(3600)); err != nil {
		t.Fatal(err)
	}
	const later = 205
	for i := range later {
		if _, err := repo.Publish(ctx, uint64(i+1), withHostCheck(week), 1, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	service, _ := newService(t, repo)
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	if snapshot, _ := service.Snapshot(); snapshot.Revision.Revision != later+1 {
		t.Fatalf("a chosen week was replaced: revision %d", snapshot.Revision.Revision)
	}
}

// unreadableHistory cannot list its revisions.
type unreadableHistory struct{ runtimeconfig.Repository }

func (unreadableHistory) ListRevisions(context.Context, int, uint64) ([]runtimeconfig.Revision, error) {
	return nil, errors.New("damaged revision")
}

func TestAnUnreadableHistoryKeepsTheIntervalAndTheServerStarts(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	if _, err := repo.Seed(ctx, withHostCheck(week)); err != nil {
		t.Fatal(err)
	}
	service, _ := newService(t, unreadableHistory{repo})
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	if snapshot, _ := service.Snapshot(); snapshot.Revision.Revision != 1 {
		t.Fatalf("revision = %d", snapshot.Revision.Revision)
	}
}

// lateRepository lets every process read the first revision before any of them
// publishes.
type lateRepository struct {
	runtimeconfig.Repository
	first *sync.Once
	read  *sync.WaitGroup
}

func (r lateRepository) ListRevisions(ctx context.Context, limit int, before uint64) ([]runtimeconfig.Revision, error) {
	revisions, err := r.Repository.ListRevisions(ctx, limit, before)
	r.first.Do(func() {
		r.read.Done()
		r.read.Wait()
	})
	return revisions, err
}

func TestProcessesThatStartTogetherReplaceItOnce(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	if _, err := repo.Seed(ctx, withHostCheck(week)); err != nil {
		t.Fatal(err)
	}
	const processes = 4
	var read, done sync.WaitGroup
	read.Add(processes)
	for range processes {
		service, _ := newService(t, lateRepository{repo, &sync.Once{}, &read})
		done.Add(1)
		go func() {
			defer done.Done()
			if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
				t.Error(err)
			}
			if snapshot, _ := service.Snapshot(); snapshot.Revision.Revision != 2 {
				t.Errorf("started with revision %d", snapshot.Revision.Revision)
			}
		}()
	}
	done.Wait()
	if current, err := repo.Current(ctx); err != nil || current.Revision != 2 {
		t.Fatalf("current = %d, %v", current.Revision, err)
	}
}
