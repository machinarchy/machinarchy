package service

import (
	"context"
	"sync"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// maxCachedItemKeys bounds what a server remembers: 1,000 revisions with the
// most items a revision may have, a few tens of megabytes.
const maxCachedItemKeys = 100_000

type revisionKey struct {
	workspaceID     domain.WorkspaceID
	configurationID resource.ID
	number          uint64
}

// revisionKeyCache remembers what the items of a revision manage (targetKeys).
// A stored revision never changes and its Configuration's ID is not used again,
// so an entry is never out of date. The maps are shared: nobody writes to them.
type revisionKeyCache struct {
	mu    sync.Mutex
	limit int
	items int
	keys  map[revisionKey]map[[2]string]string
}

func newRevisionKeyCache(limit int) *revisionKeyCache {
	return &revisionKeyCache{limit: limit, keys: map[revisionKey]map[[2]string]string{}}
}

func (c *revisionKeyCache) get(key revisionKey) (map[[2]string]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	found, ok := c.keys[key]
	return found, ok
}

// put starts over when the limit is reached.
func (c *revisionKeyCache) put(key revisionKey, keys map[[2]string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.keys[key]; ok {
		return
	}
	if c.items+len(keys) > c.limit {
		c.items = 0
		clear(c.keys)
	}
	c.items += len(keys)
	c.keys[key] = keys
}

// assignedKeys returns the targetKeys of the revision an assignment pins.
func (s *configReader) assignedKeys(ctx context.Context, workspaceID domain.WorkspaceID, assignment *resource.ConfigAssignment) (map[[2]string]string, error) {
	key := revisionKey{workspaceID: workspaceID, configurationID: assignment.ConfigurationID, number: assignment.Revision}
	if keys, ok := s.itemKeys.get(key); ok {
		return keys, nil
	}
	parsed, err := s.parsedRevision(ctx, workspaceID, assignment)
	if err != nil {
		return nil, err
	}
	keys, err := targetKeys(parsed)
	if err != nil {
		return nil, err
	}
	s.itemKeys.put(key, keys)
	return keys, nil
}
