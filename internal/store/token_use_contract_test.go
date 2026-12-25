package store_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/accounts"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// statements records what a store sends to the database.
type statements struct {
	driver driver.Driver
	dsn    string
	mu     sync.Mutex
	sent   []string
	refuse string
	hook   func(query string)
}

func (s *statements) Driver() driver.Driver { return s.driver }

func (s *statements) Connect(context.Context) (driver.Conn, error) {
	conn, err := s.driver.Open(s.dsn)
	return recordedConn{conn, s}, err
}

// refusing makes statements that start with prefix fail; "" ends it.
func (s *statements) refusing(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = prefix
}

// before calls hook ahead of each statement; nil ends it.
func (s *statements) before(hook func(query string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = hook
}

// take returns how many statements started with prefix since the last call.
func (s *statements) take(prefix string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, query := range s.sent {
		if strings.HasPrefix(query, prefix) {
			n++
		}
	}
	s.sent = nil
	return n
}

type recordedConn struct {
	driver.Conn
	log *statements
}

func (c recordedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	c.log.mu.Lock()
	c.log.sent = append(c.log.sent, query)
	refused := c.log.refuse != "" && strings.HasPrefix(query, c.log.refuse)
	hook := c.log.hook
	c.log.mu.Unlock()
	if hook != nil {
		hook(query)
	}
	if refused {
		return nil, errors.New("refused by the test")
	}
	return c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
}

func (c recordedConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
}

// recorded opens a second account store on the fixture's database, as another
// server would, and records its statements.
func (f *fixture) recorded(t *testing.T) (*accounts.Store, *statements) {
	t.Helper()
	log := &statements{driver: f.raw(t).Driver(), dsn: f.cfg.SQLitePath}
	dialect := sqldialect.SQLite
	if f.engine == store.EnginePostgres {
		log.dsn, dialect = f.cfg.PostgresURL, sqldialect.PostgreSQL
	}
	db := sql.OpenDB(log)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(8)
	if f.engine == store.EngineSQLite {
		db.SetMaxOpenConns(1)
	}
	s, err := accounts.New(db, dialect, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s, log
}

// testAPITokenUseIsWrittenOnceAMinute: the time of use is written when it is a
// minute old and not tried again with each request (145.37).
func testAPITokenUseIsWrittenOnceAMinute(t *testing.T, f *fixture) {
	ctx := context.Background()
	const write = "UPDATE api_tokens"
	token := seedToken(f.member(t, "carol", domain.RoleOwner).ID, 1)
	if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	used := func(ago time.Duration) {
		t.Helper()
		if _, err := f.stores.DB.Exec(f.pick(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, `UPDATE api_tokens SET last_used_at = $1 WHERE id = $2`),
			sqldialect.Time(time.Now().Add(-ago)), token.ID); err != nil {
			t.Fatal(err)
		}
	}
	shownAge := func() time.Duration {
		t.Helper()
		tokens, _, err := f.stores.Access.ListAPITokens(ctx, token.UserID, token.WorkspaceID, "", 0)
		if err != nil || len(tokens) != 1 || tokens[0].LastUsedAt == nil {
			t.Fatalf("tokens = %+v, %v; want one that was used", tokens, err)
		}
		return time.Since(*tokens[0].LastUsedAt)
	}
	resolve := func(s *accounts.Store) {
		t.Helper()
		if _, err := s.ResolveAPIToken(ctx, token.TokenHash); err != nil {
			t.Error(err)
		}
	}

	server, log := f.recorded(t)
	for range 10 {
		resolve(server)
	}
	if n := log.take(write); n != 1 {
		t.Errorf("10 requests with a new token sent %d writes, want 1", n)
	}

	// Requests at once, on a server that has not seen the token yet.
	server, log = f.recorded(t)
	used(2 * time.Minute)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resolve(server)
		}()
	}
	wg.Wait()
	if n := log.take(write); n != 1 {
		t.Errorf("20 requests at once sent %d writes, want 1", n)
	}
	if age := shownAge(); age > 30*time.Second {
		t.Errorf("last use shown %v ago, want just now", age)
	}

	// What another server wrote counts, and only for as long as it is fresh:
	// the time shown is never more than a minute behind.
	server, log = f.recorded(t)
	used(30 * time.Second)
	resolve(server)
	if n := log.take(write); n != 0 {
		t.Errorf("a use another server wrote 30 s ago was written again (%d)", n)
	}
	used(61 * time.Second)
	resolve(server)
	if n, age := log.take(write), shownAge(); n != 1 || age > 30*time.Second {
		t.Errorf("61 s after another server's write: %d writes, shown %v ago; want 1, just now", n, age)
	}

	// A write that failed is tried again by the next request, which is let in.
	server, log = f.recorded(t)
	used(2 * time.Minute)
	log.refusing(write)
	resolve(server)
	log.refusing("")
	resolve(server)
	if n, age := log.take(write), shownAge(); n != 2 || age > 30*time.Second {
		t.Errorf("after a failed write: %d writes, shown %v ago; want 2, just now", n, age)
	}

	// Nothing is remembered about whether a token is good.
	if err := f.stores.Access.RevokeAPIToken(ctx, token.ID, token.UserID, token.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := server.ResolveAPIToken(ctx, token.TokenHash); !errors.Is(err, domain.ErrAPITokenNotFound) {
		t.Errorf("a revoked token on a server that just accepted it = %v, want ErrAPITokenNotFound", err)
	}
	if n := log.take(write); n != 0 {
		t.Errorf("a refused token sent %d writes", n)
	}
}
