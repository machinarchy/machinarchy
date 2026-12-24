package managedresource

import "sync"

// userLimit counts what is open or running at once, by user and in total, on
// this server. The zero value is ready.
type userLimit struct {
	mu     sync.Mutex
	total  int
	byUser map[int]int
}

// take holds a place for the user, or reports that a limit is reached. A
// user's API tokens count as the user, so that more tokens do not give more
// places.
func (l *userLimit) take(userID, perUser, total int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= total || l.byUser[userID] >= perUser {
		return false
	}
	if l.byUser == nil {
		l.byUser = map[int]int{}
	}
	l.total++
	l.byUser[userID]++
	return true
}

// release gives back a place that take held.
func (l *userLimit) release(userID int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	if l.byUser[userID]--; l.byUser[userID] <= 0 {
		delete(l.byUser, userID)
	}
}
