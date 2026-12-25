package accounts

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// apiTokenTouchInterval is the most often a token's last-used time is written.
const apiTokenTouchInterval = time.Minute

// tokenUses holds when this process last wrote the use of a token. It decides
// only about that write, never whether a token is accepted.
type tokenUses struct {
	mu      sync.Mutex
	written map[int]time.Time
}

// claim reports whether the caller is to write the use of token id at now:
// true once per interval, so requests at once send one write.
func (u *tokenUses) claim(id int, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if at, ok := u.written[id]; ok && now.Sub(at) < apiTokenTouchInterval {
		return false
	}
	if u.written == nil {
		u.written = map[int]time.Time{}
	}
	maps.DeleteFunc(u.written, func(_ int, at time.Time) bool { return now.Sub(at) >= apiTokenTouchInterval })
	u.written[id] = now
	return true
}

// release lets the next request write the use of token id.
func (u *tokenUses) release(id int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.written, id)
}

// touchAPIToken records that a token whose stored time of use is due was just
// used (the comparison is repeated in the database, so it holds across
// processes). A failure is logged and ignored: the request is already
// authenticated, and the next one writes.
func (s *Store) touchAPIToken(ctx context.Context, id int, now time.Time) {
	if !s.tokenUses.claim(id, now) {
		return
	}
	_, err := s.db.ExecContext(ctx, s.bind(`UPDATE api_tokens SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`),
		sqldialect.Time(now), id, sqldialect.Time(now.Add(-apiTokenTouchInterval)))
	if err != nil {
		s.tokenUses.release(id)
		s.logger.Warn("record API token use", "token_id", id, "error", err)
	}
}
